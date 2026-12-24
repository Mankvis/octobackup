// Package api exposes HTTP health, status, WebUI v1 APIs and asynchronous backup triggers.
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/logbuf"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/version"
	"github.com/Mankvis/octobackup/internal/webui"
)

const (
	sessionCookieName = "octobackup_session"
	sessionTTL        = 24 * time.Hour
	maxSessions       = 64
	csrfHeaderName    = "X-Octobackup-Requested-With"
	csrfHeaderValue   = "1"

	loginWindow      = time.Minute
	loginHostLimit   = 10
	loginGlobalLimit = 60
)

type Runner interface {
	Start(context.Context, string) (string, error)
	Active() *backup.ActiveRun
	Snapshot() (state.Snapshot, error)
}

type DeleteReposResult struct {
	Deleted         int `json:"deleted"`
	DeletedFiles    int `json:"deleted_files"`
	KeptSharedFiles int `json:"kept_shared_files"`
}

type RepoDeleter interface {
	DeleteRepos(ctx context.Context, keys []string, deleteFiles bool) (DeleteReposResult, error)
}

type SourceInfo struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type TargetInfo struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
}

type ScheduleInfo struct {
	Enabled bool
	Cron    string
	NextRun func() *time.Time
}

type Options struct {
	HTTP             config.HTTP
	DataDir          string
	Sources          []SourceInfo
	Targets          []TargetInfo
	Schedule         ScheduleInfo
	Runner           Runner
	RepoDeleter      RepoDeleter
	ConfigController ConfigController
	Logs             *logbuf.Buffer
	WebUI            fs.FS
	Logger           *slog.Logger
}

type sessionStore struct {
	mu   sync.Mutex
	data map[string]time.Time
	now  func() time.Time
}

func newSessionStore(now func() time.Time) *sessionStore {
	return &sessionStore{data: make(map[string]time.Time), now: now}
}

func (s *sessionStore) create() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.data {
		if !exp.After(now) {
			delete(s.data, k)
		}
	}
	for len(s.data) >= maxSessions {
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range s.data {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey, oldestExp = k, exp
			}
		}
		delete(s.data, oldestKey)
	}
	s.data[token] = now.Add(sessionTTL)
	return token, nil
}

func (s *sessionStore) valid(token string) bool {
	if token == "" {
		return false
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.data[token]
	if !ok {
		return false
	}
	if !exp.After(now) {
		delete(s.data, token)
		return false
	}
	return true
}

func (s *sessionStore) delete(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, token)
}

type loginLimiter struct {
	mu     sync.Mutex
	byHost map[string][]time.Time
	global []time.Time
	now    func() time.Time
}

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{byHost: make(map[string][]time.Time), now: now}
}

func (l *loginLimiter) allow(remoteAddr string) (bool, int) {
	host := remoteHost(remoteAddr)
	now := l.now()
	cutoff := now.Add(-loginWindow)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.global = pruneTimes(l.global, cutoff)
	if len(l.global) >= loginGlobalLimit {
		return false, retrySeconds(l.global[0], now)
	}
	entries := pruneTimes(l.byHost[host], cutoff)
	if len(entries) == 0 {
		delete(l.byHost, host)
	} else {
		l.byHost[host] = entries
	}
	if len(entries) >= loginHostLimit {
		return false, retrySeconds(entries[0], now)
	}
	return true, 0
}

func (l *loginLimiter) recordFailure(remoteAddr string) {
	host := remoteHost(remoteAddr)
	now := l.now()
	cutoff := now.Add(-loginWindow)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.global = append(pruneTimes(l.global, cutoff), now)
	// Bound per-host map size defensively against spoofed connection floods.
	if len(l.byHost) > 1024 {
		for k, times := range l.byHost {
			pruned := pruneTimes(times, cutoff)
			if len(pruned) == 0 {
				delete(l.byHost, k)
			} else {
				l.byHost[k] = pruned
			}
		}
	}
	l.byHost[host] = append(pruneTimes(l.byHost[host], cutoff), now)
}

func pruneTimes(times []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(times) && !times[i].After(cutoff) {
		i++
	}
	if i == 0 {
		return times
	}
	return append([]time.Time(nil), times[i:]...)
}

func retrySeconds(oldest, now time.Time) int {
	rem := oldest.Add(loginWindow).Sub(now)
	secs := int(rem.Seconds()) + 1
	if secs < 1 {
		return 1
	}
	return secs
}

func remoteHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(remoteAddr)
}

type handlers struct {
	ctx          context.Context
	runner       Runner
	configCtrl   ConfigController
	token        string
	dataDir      string
	sources      []SourceInfo
	targets      []TargetInfo
	schedule     ScheduleInfo
	logs         *logbuf.Buffer
	webuiEnabled bool
	log          *slog.Logger
	sessions     *sessionStore
	limiter      *loginLimiter
	repoDeleter  RepoDeleter
}

func New(ctx context.Context, cfg config.HTTP, runner Runner, logger *slog.Logger) *http.Server {
	return NewWithOptions(ctx, Options{HTTP: cfg, Runner: runner, Logger: logger})
}

func NewWithOptions(ctx context.Context, opts Options) *http.Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.HTTP.Token == "" && !loopback(opts.HTTP.BindAddr) {
		logger.Warn("HTTP listens beyond loopback without API_TOKEN; status is redacted and triggers are disabled", "address", opts.HTTP.BindAddr)
	}
	uiReady := webui.Available(opts.WebUI)
	repoDeleter := opts.RepoDeleter
	if repoDeleter == nil {
		repoDeleter, _ = opts.Runner.(RepoDeleter)
	}
	if repoDeleter == nil {
		repoDeleter, _ = opts.ConfigController.(RepoDeleter)
	}
	nowFn := time.Now
	h := &handlers{
		ctx:          ctx,
		runner:       opts.Runner,
		configCtrl:   opts.ConfigController,
		repoDeleter:  repoDeleter,
		token:        opts.HTTP.Token,
		dataDir:      opts.DataDir,
		sources:      append([]SourceInfo(nil), opts.Sources...),
		targets:      append([]TargetInfo(nil), opts.Targets...),
		schedule:     opts.Schedule,
		logs:         opts.Logs,
		webuiEnabled: uiReady,
		log:          logger,
		sessions:     newSessionStore(nowFn),
		limiter:      newLoginLimiter(nowFn),
	}
	mux := http.NewServeMux()
	// Legacy endpoints (100% backward compatible)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /status", h.statusLegacy)
	mux.HandleFunc("POST /trigger", h.trigger)

	// v1 API endpoints
	mux.HandleFunc("GET /api/v1/meta", h.meta)
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("POST /api/v1/auth/logout", h.logout)
	mux.HandleFunc("GET /api/v1/status", h.statusV1)
	mux.HandleFunc("GET /api/v1/repos", h.repos)
	mux.HandleFunc("POST /api/v1/repos/delete", h.deleteRepos)
	mux.HandleFunc("GET /api/v1/runs", h.runs)
	mux.HandleFunc("GET /api/v1/logs", h.logsHandler)
	mux.HandleFunc("POST /api/v1/trigger", h.trigger)
	mux.HandleFunc("GET /api/v1/config", h.getConfig)
	mux.HandleFunc("PUT /api/v1/config", h.putConfig)
	mux.HandleFunc("POST /api/v1/config/export", h.exportConfig)
	mux.HandleFunc("POST /api/v1/config/reveal-secret", h.revealSecret)
	mux.HandleFunc("POST /api/v1/sources/probe", h.probeSource)
	mux.HandleFunc("POST /api/v1/targets/probe", h.probeTarget)
	mux.HandleFunc("GET /api/v1/oauth/providers", h.oauthProviders)
	mux.HandleFunc("POST /api/v1/oauth/start", h.oauthStart)
	mux.HandleFunc("POST /api/v1/oauth/exchange", h.oauthExchange)
	mux.HandleFunc("GET /api/v1/oauth/status", h.oauthStatus)
	mux.HandleFunc("GET /api/v1/oauth/callback", h.oauthCallback)

	// Unmatched /api/* always returns JSON 404 (never falls through to SPA HTML)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})

	if uiReady {
		mux.Handle("/", webui.NewHandler(opts.WebUI))
	}

	return &http.Server{
		Addr:              opts.HTTP.BindAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func errorMentionsSource(errMsg, sourceID string) bool {
	if errMsg == "" || sourceID == "" {
		return false
	}
	isIDChar := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
	}
	for start := 0; start < len(errMsg); {
		idx := strings.Index(errMsg[start:], sourceID)
		if idx < 0 {
			return false
		}
		abs := start + idx
		end := abs + len(sourceID)
		leftOK := abs == 0 || !isIDChar(errMsg[abs-1])
		rightOK := end == len(errMsg) || !isIDChar(errMsg[end])
		if leftOK && rightOK {
			return true
		}
		start = abs + 1
	}
	return false
}

func loopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

func (h *handlers) matchToken(candidate string) bool {
	if h.token == "" || candidate == "" {
		return false
	}
	want, got := sha256.Sum256([]byte(h.token)), sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

func (h *handlers) authStatus(req *http.Request) (ok bool, viaCookie bool) {
	if h.token == "" {
		return false, false
	}
	values := req.Header.Values("Authorization")
	if len(values) == 1 {
		scheme, token, cut := strings.Cut(values[0], " ")
		if cut && strings.EqualFold(scheme, "Bearer") && h.matchToken(token) {
			return true, false
		}
	}
	if cookie, err := req.Cookie(sessionCookieName); err == nil && h.sessions.valid(cookie.Value) {
		return true, true
	}
	return false, false
}

func (h *handlers) authorized(req *http.Request) bool {
	ok, _ := h.authStatus(req)
	return ok
}

func (h *handlers) requireAuth(w http.ResponseWriter, req *http.Request) (ok bool, viaCookie bool) {
	if h.token == "" {
		respond(w, http.StatusForbidden, map[string]string{"error": "endpoint requires API_TOKEN"})
		return false, false
	}
	ok, viaCookie = h.authStatus(req)
	if !ok {
		unauthorized(w)
		return false, false
	}
	return true, viaCookie
}

func checkCSRF(w http.ResponseWriter, req *http.Request) bool {
	if req.Header.Get(csrfHeaderName) != csrfHeaderValue {
		respond(w, http.StatusForbidden, map[string]string{"error": "missing required CSRF header"})
		return false
	}
	return true
}

func isHTTPS(req *http.Request) bool {
	if req.TLS != nil {
		return true
	}
	// Accept single-value X-Forwarded-Proto only (no comma list parsing).
	proto := strings.TrimSpace(req.Header.Get("X-Forwarded-Proto"))
	return strings.EqualFold(proto, "https")
}

func (h *handlers) meta(w http.ResponseWriter, req *http.Request) {
	respond(w, http.StatusOK, map[string]any{
		"version":       version.Number,
		"auth_required": h.token != "",
		"authenticated": h.authorized(req),
		"webui_enabled": h.webuiEnabled,
	})
}

func (h *handlers) login(w http.ResponseWriter, req *http.Request) {
	if h.token == "" {
		respond(w, http.StatusForbidden, map[string]string{"error": "login requires API_TOKEN"})
		return
	}
	if allowed, retryAfter := h.limiter.allow(req.RemoteAddr); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		respond(w, http.StatusTooManyRequests, map[string]any{"error": "too many failed login attempts", "retry_after": retryAfter})
		return
	}
	type loginBody struct {
		Token string `json:"token"`
	}
	var body loginBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1024))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&body)
	if err != nil || decoder.Decode(new(any)) != io.EOF || body.Token == "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "expected JSON object with token"})
		return
	}
	if !h.matchToken(body.Token) {
		h.limiter.recordFailure(req.RemoteAddr)
		respond(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
		return
	}
	sessionToken, err := h.sessions.create()
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": "could not create session"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(req),
		SameSite: http.SameSiteStrictMode,
	})
	respond(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handlers) logout(w http.ResponseWriter, req *http.Request) {
	if !checkCSRF(w, req) {
		return
	}
	if cookie, err := req.Cookie(sessionCookieName); err == nil {
		h.sessions.delete(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(req),
		SameSite: http.SameSiteStrictMode,
	})
	respond(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handlers) statusLegacy(w http.ResponseWriter, req *http.Request) {
	if h.token != "" && !h.authorized(req) {
		unauthorized(w)
		return
	}
	snapshot, err := h.runner.Snapshot()
	if err != nil {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "backup state unavailable"})
		return
	}
	active := h.runner.Active()
	if h.token != "" {
		respond(w, http.StatusOK, struct {
			Running bool              `json:"running"`
			Active  *backup.ActiveRun `json:"active_run,omitempty"`
			state.Snapshot
		}{active != nil, active, snapshot})
		return
	}
	respondRedactedSummary(w, active != nil, snapshot)
}

func (h *handlers) statusV1(w http.ResponseWriter, req *http.Request) {
	authed := h.authorized(req)
	if h.token != "" && !authed {
		// Allow public redacted summary for unauthenticated Overview banner without exposing private data.
		snapshot, err := h.runner.Snapshot()
		if err != nil {
			respond(w, http.StatusServiceUnavailable, map[string]string{"error": "backup state unavailable"})
			return
		}
		respondRedactedSummary(w, h.runner.Active() != nil, snapshot)
		return
	}
	snapshot, err := h.runner.Snapshot()
	if err != nil {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "backup state unavailable"})
		return
	}
	active := h.runner.Active()
	if !authed {
		respondRedactedSummary(w, active != nil, snapshot)
		return
	}

	type sourceSummary struct {
		ID           string     `json:"id"`
		AccountID    string     `json:"account_id,omitempty"`
		Name         string     `json:"name,omitempty"`
		Type         string     `json:"type"`
		RepoCount    int        `json:"repo_count"`
		Username     string     `json:"username,omitempty"`
		Email        string     `json:"email,omitempty"`
		LastBackupAt *time.Time `json:"last_backup_at,omitempty"`
		LastStatus   string     `json:"last_status,omitempty"`
		LastError    string     `json:"last_error,omitempty"`
		FailedCount  int        `json:"failed_count,omitempty"`
	}
	type targetSummary struct {
		ID              string     `json:"id"`
		Type            string     `json:"type"`
		Name            string     `json:"name,omitempty"`
		LastSyncedCount int        `json:"last_synced_count"`
		LastSyncedAt    *time.Time `json:"last_synced_at,omitempty"`
		LastStatus      string     `json:"last_status,omitempty"`
		LastError       string     `json:"last_error,omitempty"`
	}
	type schedulePayload struct {
		Enabled   bool       `json:"enabled"`
		Cron      string     `json:"cron,omitempty"`
		NextRunAt *time.Time `json:"next_run_at,omitempty"`
	}

	srcList := h.sources
	tgtList := h.targets
	var liveCfg config.Config
	schedEnabled := h.schedule.Enabled
	schedCron := h.schedule.Cron
	if h.configCtrl != nil {
		live := h.configCtrl.Config()
		liveCfg = live
		srcList = make([]SourceInfo, 0, len(live.Sources))
		for _, s := range live.Sources {
			srcList = append(srcList, SourceInfo{ID: s.ID, Type: s.Type})
		}
		tgtList = make([]TargetInfo, 0, len(live.Targets))
		for _, t := range live.Targets {
			tgtList = append(tgtList, TargetInfo{ID: t.ID, Type: t.Type, Name: t.Name})
		}
		schedEnabled = live.Schedule.Enabled
		schedCron = live.Schedule.Cron
	}

	type sourceAgg struct {
		repoCount   int
		failedCount int
		lastSuccess *time.Time
		lastError   string
		ownerCounts map[string]int
	}
	aggBySource := make(map[string]*sourceAgg, len(srcList))
	for _, repo := range snapshot.Repos {
		agg := aggBySource[repo.SourceID]
		if agg == nil {
			agg = &sourceAgg{ownerCounts: make(map[string]int)}
			aggBySource[repo.SourceID] = agg
		}
		agg.repoCount++
		if repo.LastSuccessAt != nil && (agg.lastSuccess == nil || repo.LastSuccessAt.After(*agg.lastSuccess)) {
			ts := *repo.LastSuccessAt
			agg.lastSuccess = &ts
		}
		if repo.Status == "failed" {
			agg.failedCount++
			if agg.lastError == "" && repo.LastError != "" {
				agg.lastError = repo.LastError
			}
		}
		if owner, _, ok := strings.Cut(repo.FullName, "/"); ok && owner != "" {
			agg.ownerCounts[owner]++
		}
	}

	sources := make([]sourceSummary, 0, len(srcList))
	for _, s := range srcList {
		item := sourceSummary{ID: s.ID, Type: s.Type}
		if acct, ok := snapshot.SourceAccounts[s.ID]; ok {
			item.Username = acct.Username
			item.Email = acct.Email
		}
		if agg := aggBySource[s.ID]; agg != nil {
			item.RepoCount = agg.repoCount
			item.FailedCount = agg.failedCount
			if item.Username == "" && len(agg.ownerCounts) > 0 {
				var bestOwner string
				var bestCount int
				for owner, c := range agg.ownerCounts {
					if c > bestCount || (c == bestCount && (bestOwner == "" || owner < bestOwner)) {
						bestOwner, bestCount = owner, c
					}
				}
				item.Username = bestOwner
			}
			if agg.lastSuccess != nil {
				item.LastBackupAt = agg.lastSuccess
				item.LastStatus = "success"
			}
			if agg.failedCount > 0 {
				item.LastStatus = "partial_failure"
				if agg.failedCount == agg.repoCount {
					item.LastStatus = "failed"
				}
				item.LastError = agg.lastError
			}
		}
		if run := snapshot.LastRun; run != nil {
			runAt := run.StartedAt
			if run.FinishedAt != nil {
				runAt = *run.FinishedAt
			}
			mentionsSource := errorMentionsSource(run.Error, s.ID)
			if run.Status == "failed" && (mentionsSource || len(srcList) == 1) {
				ts := runAt
				item.LastBackupAt = &ts
				item.LastStatus = "failed"
				if run.Error != "" {
					item.LastError = run.Error
				}
			} else if item.LastBackupAt == nil && item.RepoCount > 0 && run.Status != "running" {
				ts := runAt
				item.LastBackupAt = &ts
				if item.LastStatus == "" {
					item.LastStatus = run.Status
				}
			} else if item.LastBackupAt != nil && run.Status == "success" && runAt.After(*item.LastBackupAt) && item.FailedCount == 0 {
				ts := runAt
				item.LastBackupAt = &ts
				item.LastStatus = "success"
			}
		}
		if h.configCtrl != nil {
			for _, configured := range liveCfg.Sources {
				if configured.ID == s.ID {
					item.AccountID, item.Name = configured.AccountID, configured.Name
					break
				}
			}
			if item.AccountID != "" {
				if acct, ok := snapshot.SourceAccounts[item.AccountID]; ok {
					if acct.Username != "" {
						item.Username = acct.Username
					}
					if acct.Email != "" {
						item.Email = acct.Email
					}
				}
			}
		}
		sources = append(sources, item)
	}
	accounts := make([]sourceSummary, 0)
	if h.configCtrl != nil {
		accountConfigs := append([]config.Account(nil), liveCfg.Accounts...)
		seen := make(map[string]bool, len(accountConfigs))
		for _, a := range accountConfigs {
			seen[a.ID] = true
		}
		for _, s := range liveCfg.Sources {
			if s.AccountID == "" && !seen[s.ID] {
				accountConfigs = append(accountConfigs, config.Account{ID: s.ID, Name: s.Name, Type: s.Type})
				seen[s.ID] = true
			}
		}
		for _, acct := range accountConfigs {
			item := sourceSummary{ID: acct.ID, Name: acct.Name, Type: acct.Type}
			if account, ok := snapshot.SourceAccounts[acct.ID]; ok {
				item.Username, item.Email = account.Username, account.Email
			}
			for _, task := range sources {
				if task.AccountID != acct.ID && !(task.AccountID == "" && task.ID == acct.ID) {
					continue
				}
				item.RepoCount += task.RepoCount
				item.FailedCount += task.FailedCount
				if item.Username == "" {
					item.Username = task.Username
				}
				if item.Email == "" {
					item.Email = task.Email
				}
				if task.LastBackupAt != nil && (item.LastBackupAt == nil || task.LastBackupAt.After(*item.LastBackupAt)) {
					ts := *task.LastBackupAt
					item.LastBackupAt = &ts
					item.LastStatus = task.LastStatus
					item.LastError = task.LastError
				}
				if task.LastError != "" && item.LastError == "" {
					item.LastError = task.LastError
				}
			}
			if item.FailedCount > 0 {
				item.LastStatus = "partial_failure"
				if item.FailedCount == item.RepoCount {
					item.LastStatus = "failed"
				}
			}
			accounts = append(accounts, item)
		}
	}
	targets := make([]targetSummary, 0, len(tgtList))
	for _, t := range tgtList {
		ts := snapshot.TargetStates[t.ID]
		targets = append(targets, targetSummary{ID: t.ID, Type: t.Type, Name: t.Name, LastSyncedCount: snapshot.TargetCounts[t.ID], LastSyncedAt: ts.LastSyncedAt, LastStatus: ts.LastStatus, LastError: ts.LastError})
	}

	var summary state.Summary
	if snapshot.LastRun != nil {
		summary = snapshot.LastRun.Summary
	} else {
		summary.Total = len(snapshot.Repos)
	}
	var nextRun *time.Time
	if schedEnabled && h.schedule.NextRun != nil {
		nextRun = h.schedule.NextRun()
	}
	recent := snapshot.RecentRuns
	if recent == nil {
		recent = []state.Run{}
	}
	respond(w, http.StatusOK, struct {
		Running    bool              `json:"running"`
		ActiveRun  *backup.ActiveRun `json:"active_run"`
		DataDir    string            `json:"data_dir"`
		RepoCount  int               `json:"repo_count"`
		LastRun    *state.Run        `json:"last_run"`
		RecentRuns []state.Run       `json:"recent_runs"`
		Summary    state.Summary     `json:"summary"`
		Sources    []sourceSummary   `json:"sources"`
		Accounts   []sourceSummary   `json:"accounts"`
		Targets    []targetSummary   `json:"targets"`
		Schedule   schedulePayload   `json:"schedule"`
	}{
		Running:    active != nil,
		ActiveRun:  active,
		DataDir:    h.dataDir,
		RepoCount:  len(snapshot.Repos),
		LastRun:    snapshot.LastRun,
		RecentRuns: recent,
		Summary:    summary,
		Sources:    sources,
		Accounts:   accounts,
		Targets:    targets,
		Schedule: schedulePayload{
			Enabled:   schedEnabled,
			Cron:      schedCron,
			NextRunAt: nextRun,
		},
	})
}

func respondRedactedSummary(w http.ResponseWriter, running bool, snapshot state.Snapshot) {
	// Construct an allowlisted shape so private names or error fields cannot leak.
	type runSummary struct {
		Status     string        `json:"status"`
		StartedAt  time.Time     `json:"started_at"`
		FinishedAt *time.Time    `json:"finished_at,omitempty"`
		Summary    state.Summary `json:"summary"`
	}
	var last *runSummary
	if run := snapshot.LastRun; run != nil {
		last = &runSummary{run.Status, run.StartedAt, run.FinishedAt, run.Summary}
	}
	respond(w, http.StatusOK, struct {
		Running   bool        `json:"running"`
		RepoCount int         `json:"repo_count"`
		LastRun   *runSummary `json:"last_run"`
	}{running, len(snapshot.Repos), last})
}

func (h *handlers) repos(w http.ResponseWriter, req *http.Request) {
	if ok, _ := h.requireAuth(w, req); !ok {
		return
	}
	snapshot, err := h.runner.Snapshot()
	if err != nil {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "backup state unavailable"})
		return
	}

	q := req.URL.Query()
	sourceFilter := strings.TrimSpace(q.Get("source"))
	statusFilter := strings.TrimSpace(q.Get("status"))
	privateFilter := strings.TrimSpace(q.Get("private"))
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))

	page := parsePositiveInt(q.Get("page"), 1, 1, 100000)
	pageSize := parsePositiveInt(q.Get("page_size"), 50, 1, 200)

	configuredSources := make(map[string]bool)
	if h.configCtrl != nil {
		for _, configured := range h.configCtrl.Config().Sources {
			configuredSources[configured.ID] = true
		}
	} else {
		for _, configured := range h.sources {
			configuredSources[configured.ID] = true
		}
	}
	availableSet := make(map[string]bool, len(snapshot.Repos))
	for _, r := range snapshot.Repos {
		availableSet[r.SourceID] = true
	}
	availableSources := make([]string, 0, len(availableSet))
	for sourceID := range availableSet {
		availableSources = append(availableSources, sourceID)
	}
	sort.Strings(availableSources)

	type repoDTO struct {
		Key                 string     `json:"key"`
		SourceID            string     `json:"source_id"`
		Host                string     `json:"host"`
		FullName            string     `json:"full_name"`
		Private             bool       `json:"private"`
		Status              string     `json:"status"`
		PushedAt            *time.Time `json:"pushed_at,omitempty"`
		LastFullFetchAt     *time.Time `json:"last_full_fetch_at,omitempty"`
		LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
		ConsecutiveFailures int        `json:"consecutive_failures"`
		LastError           string     `json:"last_error"`
		LocalPath           string     `json:"local_path"`
		WikiPath            string     `json:"wiki_path,omitempty"`
		LFSFetched          bool       `json:"lfs_fetched,omitempty"`
		SnapshotFallback    bool       `json:"snapshot_fallback,omitempty"`
		ArchivePath         string     `json:"archive_path,omitempty"`
		OrphanSource        bool       `json:"orphan_source,omitempty"`
	}

	filtered := make([]repoDTO, 0, len(snapshot.Repos))
	for key, r := range snapshot.Repos {
		if sourceFilter != "" && r.SourceID != sourceFilter {
			continue
		}
		if statusFilter != "" && r.Status != statusFilter {
			continue
		}
		if privateFilter == "true" && !r.Private {
			continue
		}
		if privateFilter == "false" && r.Private {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(r.FullName), search) {
			continue
		}
		filtered = append(filtered, repoDTO{
			Key:                 key,
			SourceID:            r.SourceID,
			Host:                r.Host,
			FullName:            r.FullName,
			Private:             r.Private,
			Status:              r.Status,
			PushedAt:            r.PushedAt,
			LastFullFetchAt:     r.LastFullFetchAt,
			LastSuccessAt:       r.LastSuccessAt,
			ConsecutiveFailures: r.ConsecutiveFailures,
			LastError:           r.LastError,
			LocalPath:           r.LocalPath,
			WikiPath:            r.WikiPath,
			LFSFetched:          r.LFSFetched,
			SnapshotFallback:    r.SnapshotFallback,
			ArchivePath:         r.ArchivePath,
			OrphanSource:        !configuredSources[r.SourceID],
		})
	}

	// Deterministic sort: failed repositories first, then case-insensitive full_name, then source_id.
	sort.Slice(filtered, func(i, j int) bool {
		fi, fj := filtered[i].Status == "failed", filtered[j].Status == "failed"
		if fi != fj {
			return fi
		}
		ni, nj := strings.ToLower(filtered[i].FullName), strings.ToLower(filtered[j].FullName)
		if ni != nj {
			return ni < nj
		}
		if filtered[i].SourceID != filtered[j].SourceID {
			return filtered[i].SourceID < filtered[j].SourceID
		}
		return filtered[i].Key < filtered[j].Key
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := min(start+pageSize, total)

	respond(w, http.StatusOK, map[string]any{
		"total":             total,
		"page":              page,
		"page_size":         pageSize,
		"repos":             filtered[start:end],
		"available_sources": availableSources,
	})
}

func (h *handlers) deleteRepos(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.repoDeleter == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "repository deletion is not enabled"})
		return
	}
	type deleteReposRequest struct {
		Keys        []string `json:"keys"`
		DeleteFiles bool     `json:"delete_files"`
	}
	var payload deleteReposRequest
	decoder := json.NewDecoder(io.LimitReader(req.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid repository deletion payload"})
		return
	}
	seen := make(map[string]bool, len(payload.Keys))
	keys := make([]string, 0, len(payload.Keys))
	for _, key := range payload.Keys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) < 1 || len(keys) > 500 {
		respond(w, http.StatusBadRequest, map[string]string{"error": "keys must contain between 1 and 500 distinct non-empty values"})
		return
	}
	result, err := h.repoDeleter.DeleteRepos(req.Context(), keys, payload.DeleteFiles)
	if err != nil {
		var conflict *backup.ConflictError
		if errors.As(err, &conflict) {
			w.Header().Set("Retry-After", strconv.Itoa(conflict.RetryAfter))
			respond(w, http.StatusConflict, map[string]any{
				"error":       conflict.Error(),
				"run_id":      conflict.RunID,
				"retry_after": conflict.RetryAfter,
			})
			return
		}
		h.log.Error("could not delete repository records", "error", err)
		respond(w, http.StatusInternalServerError, map[string]string{"error": "could not delete repository records"})
		return
	}
	respond(w, http.StatusOK, result)
}

func (h *handlers) runs(w http.ResponseWriter, req *http.Request) {
	if ok, _ := h.requireAuth(w, req); !ok {
		return
	}
	snapshot, err := h.runner.Snapshot()
	if err != nil {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "backup state unavailable"})
		return
	}
	runs := snapshot.RecentRuns
	if runs == nil {
		runs = []state.Run{}
	}
	respond(w, http.StatusOK, map[string]any{"runs": runs})
}

func (h *handlers) logsHandler(w http.ResponseWriter, req *http.Request) {
	if ok, _ := h.requireAuth(w, req); !ok {
		return
	}
	if h.logs == nil {
		respond(w, http.StatusOK, map[string]any{"entries": []logbuf.Entry{}, "next_seq": uint64(0), "truncated": false})
		return
	}
	q := req.URL.Query()
	var since uint64
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			since = parsed
		}
	}
	limit := parsePositiveInt(q.Get("limit"), 200, 1, logbuf.DefaultCapacity)
	entries, nextSeq, truncated := h.logs.Query(since, q.Get("level"), limit)
	respond(w, http.StatusOK, map[string]any{
		"entries":   entries,
		"next_seq":  nextSeq,
		"truncated": truncated,
	})
}

func (h *handlers) trigger(w http.ResponseWriter, req *http.Request) {
	if h.token == "" {
		respond(w, http.StatusForbidden, map[string]string{"error": "manual triggers require API_TOKEN"})
		return
	}
	ok, viaCookie := h.authStatus(req)
	if !ok {
		unauthorized(w)
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	type requestBody struct {
		Mode string `json:"mode"`
	}
	body := &requestBody{Mode: backup.Incremental}
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1024))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&body)
	validBody := err == io.EOF || (err == nil && decoder.Decode(new(any)) == io.EOF)
	if !validBody || body == nil || (body.Mode != backup.Incremental && body.Mode != backup.Full) {
		respond(w, http.StatusBadRequest, map[string]string{"error": "expected an optional JSON object with mode incremental or full"})
		return
	}
	runID, err := h.runner.Start(h.ctx, body.Mode)
	var conflict *backup.ConflictError
	switch {
	case errors.As(err, &conflict):
		w.Header().Set("Retry-After", strconv.Itoa(conflict.RetryAfter))
		respond(w, http.StatusConflict, conflict)
	case err != nil:
		h.log.Error("could not start manual backup")
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "could not start backup"})
	default:
		respond(w, http.StatusAccepted, map[string]string{"run_id": runID})
	}
}

func parsePositiveInt(raw string, def, minVal, maxVal int) int {
	if strings.TrimSpace(raw) == "" {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < minVal {
		return def
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="octobackup"`)
	respond(w, http.StatusUnauthorized, map[string]string{"error": "valid Bearer token or session required"})
}

func respond(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
