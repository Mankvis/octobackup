package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/state"
)

type noopRunner struct{}

func (noopRunner) Start(context.Context, string) (string, error) { return "run-1", nil }
func (noopRunner) Active() *backup.ActiveRun                     { return nil }
func (noopRunner) Snapshot() (state.Snapshot, error)             { return state.Snapshot{}, nil }

type stubConfigCtrl struct {
	cfg        config.Config
	path       string
	writable   bool
	applyErr   error
	lastSecret map[string]string
	probeRepos []ProbeRepo
	probeErr   error
	lastProbe  ProbeRequest
}

func (s *stubConfigCtrl) Config() config.Config { return s.cfg }
func (s *stubConfigCtrl) ConfigPath() string    { return s.path }
func (s *stubConfigCtrl) Writable() bool        { return s.writable }
func (s *stubConfigCtrl) Apply(_ context.Context, next config.Config, secrets map[string]string) error {
	if s.applyErr != nil {
		return s.applyErr
	}
	s.cfg = next
	s.lastSecret = secrets
	return nil
}
func (s *stubConfigCtrl) ProbeSource(_ context.Context, req ProbeRequest) (ProbeResult, error) {
	s.lastProbe = req
	if s.probeErr != nil {
		return ProbeResult{}, s.probeErr
	}
	return ProbeResult{Repos: s.probeRepos, Account: &ProbeAccount{Username: "alice", Email: "alice@example.com"}}, nil
}
func (s *stubConfigCtrl) ProbeTarget(_ context.Context, _ TargetProbeRequest) (TargetProbeResult, error) {
	return TargetProbeResult{OK: true, Message: "ok"}, nil
}

func boolPtr(v bool) *bool { return &v }

func sampleConfig() config.Config {
	return config.Config{
		Sources: []config.Source{{
			ID:              "gh-main",
			Type:            "github",
			TokenEnv:        "GITHUB_TOKEN",
			Token:           "ghp_super_secret_token_value",
			TokenSource:     "file",
			Affiliation:     "owner",
			IncludeForks:    boolPtr(true),
			IncludeArchived: boolPtr(true),
		}},
		Backup: config.Backup{
			DataDir:             "/data",
			MaxConcurrency:      1,
			RequestInterval:     2 * time.Second,
			RepoTimeout:         15 * time.Minute,
			MinFreeDiskMB:       500,
			SkipUnchanged:       true,
			ForceRefreshEvery:   168 * time.Hour,
			PruneRefs:           true,
			OrphanRepos:         "archive",
			VerifyOnFull:        true,
			RepairAfterFailures: 3,
		},
		Schedule: config.Schedule{
			Enabled: true,
			Cron:    "0 3 * * *",
		},
		HTTP: config.HTTP{
			Enabled:  true,
			BindAddr: "127.0.0.1:8080",
			Token:    "admin-secret",
		},
		Log: config.Log{
			Level:  "info",
			Format: "json",
		},
	}
}

func TestConfigEndpointsAndProbe(t *testing.T) {
	ctrl := &stubConfigCtrl{
		cfg:      sampleConfig(),
		path:     "/etc/octobackup/config.yaml",
		writable: true,
		probeRepos: []ProbeRepo{
			{ID: "2", Owner: "alice", Name: "zebra", FullName: "alice/zebra", Private: true},
			{ID: "1", Owner: "alice", Name: "alpha", FullName: "alice/alpha", Private: false, HasWiki: true},
		},
	}
	h := NewWithOptions(context.Background(), Options{
		HTTP:             ctrl.cfg.HTTP,
		DataDir:          ctrl.cfg.Backup.DataDir,
		Runner:           noopRunner{},
		ConfigController: ctrl,
	}).Handler

	// Unauthenticated GET /api/v1/config must be rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Authenticated GET returns sanitized DTO without raw tokens.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_super_secret_token_value") {
		t.Fatal("raw source token leaked in GET /api/v1/config")
	}
	var got configResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Writable || len(got.Sources) != 1 || !got.Sources[0].TokenConfigured || got.Sources[0].TokenSource != "file" {
		t.Fatalf("unexpected config response: %+v", got)
	}

	// POST /api/v1/sources/probe returns sorted repos.
	probeBody := `{"source_id":"gh-main","type":"github"}`
	probeBody = `{"source_id":"gh-main","account_id":"gh-main","type":"github"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/probe", strings.NewReader(probeBody))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from probe, got %d: %s", rec.Code, rec.Body.String())
	}
	if ctrl.lastProbe.AccountID != "gh-main" {
		t.Fatalf("probe account_id was not decoded: %+v", ctrl.lastProbe)
	}
	var probeResp struct {
		Count int         `json:"count"`
		Repos []ProbeRepo `json:"repos"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeResp); err != nil {
		t.Fatal(err)
	}
	if probeResp.Count != 2 || probeResp.Repos[0].FullName != "alice/alpha" {
		t.Fatalf("unexpected probe response: %+v", probeResp)
	}

	// Probe errors must redact caller-supplied token.
	ctrl.probeErr = errors.New("failed with ghp_inline_temp_token")
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sources/probe", strings.NewReader(`{"type":"github","token":"ghp_inline_temp_token"}`))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "ghp_inline_temp_token") {
		t.Fatalf("expected 502 with redacted error, got %d: %s", rec.Code, rec.Body.String())
	}
	ctrl.probeErr = nil

	// PUT /api/v1/config via cookie requires CSRF header.
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"token":"admin-secret"}`))
	loginReq.RemoteAddr = "127.0.0.1:12345"
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d", loginRec.Code)
	}
	cookie := loginRec.Result().Cookies()[0]

	updatePayload := configUpdatePayload{
		Accounts:      got.Accounts,
		Sources:       got.Sources,
		Targets:       got.Targets,
		Backup:        got.Backup,
		Schedule:      scheduleConfigDTO{Enabled: true, Cron: "0 4 * * *"},
		Heartbeat:     got.Heartbeat,
		Notifications: got.Notifications,
		Secrets:       map[string]string{"source:gh-main": "ghp_new_saved_token"},
	}
	updatePayload.Sources[0].Include = []string{"alice/alpha"}
	rawUpdate, _ := json.Marshal(updatePayload)

	// Missing CSRF header -> 403
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(rawUpdate))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF header, got %d", rec.Code)
	}

	// With CSRF header -> 200 and updates config
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(rawUpdate))
	req.AddCookie(cookie)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT config, got %d: %s", rec.Code, rec.Body.String())
	}
	if ctrl.cfg.Schedule.Cron != "0 4 * * *" || ctrl.lastSecret["source:gh-main"] != "ghp_new_saved_token" {
		t.Fatalf("unexpected applied config/secrets: cron=%q secrets=%+v", ctrl.cfg.Schedule.Cron, ctrl.lastSecret)
	}

	// Active run conflict -> 409
	ctrl.applyErr = &backup.ConflictError{RunID: "run-9", RetryAfter: 30}
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(rawUpdate))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on active run, got %d", rec.Code)
	}

	// Read-only config -> 403
	ctrl.applyErr = ErrReadOnlyConfig
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(rawUpdate))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on read-only config, got %d", rec.Code)
	}

	// POST /api/v1/config/export renders YAML even when config file is read-only.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/config/export", bytes.NewReader(rawUpdate))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alice/alpha") || strings.Contains(rec.Body.String(), "ghp_new_saved_token") {
		t.Fatalf("unexpected export response %d: %s", rec.Code, rec.Body.String())
	}

	// POST /api/v1/config/reveal-secret requires auth + CSRF (for cookies) and sets Cache-Control: no-store.
	ctrl.cfg = sampleConfig()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/config/reveal-secret", strings.NewReader(`{"kind":"source","id":"gh-main"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated reveal-secret, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/config/reveal-secret", strings.NewReader(`{"kind":"source","id":"gh-main"}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF on reveal-secret, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/config/reveal-secret", strings.NewReader(`{"kind":"source","id":"gh-main"}`))
	req.AddCookie(cookie)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" || !strings.Contains(rec.Body.String(), "ghp_super_secret_token_value") {
		t.Fatalf("unexpected reveal-secret response %d cc=%q pragma=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"), rec.Body.String())
	}
}

func TestConfigHydratesLegacyAccountAndRevealsAccountSecret(t *testing.T) {
	cfg := sampleConfig()
	ctrl := &stubConfigCtrl{cfg: cfg, path: "/etc/config.yaml", writable: true}
	response := buildConfigResponse(ctrl)
	if len(response.Accounts) != 1 || response.Accounts[0].ID != "gh-main" || response.Sources[0].AccountID != "gh-main" {
		t.Fatalf("legacy account hydration failed: %+v", response)
	}
	h := NewWithOptions(context.Background(), Options{HTTP: cfg.HTTP, Runner: noopRunner{}, ConfigController: ctrl}).Handler
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/reveal-secret", strings.NewReader(`{"kind":"account","id":"gh-main"}`))
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), cfg.Sources[0].Token) {
		t.Fatalf("account reveal: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPayloadToConfigRejectsDanglingAccountRef(t *testing.T) {
	base := sampleConfig()
	payload := configUpdatePayload{
		Schedule: scheduleConfigDTO{
			Enabled:      base.Schedule.Enabled,
			Cron:         base.Schedule.Cron,
			RunOnStartup: base.Schedule.RunOnStartup,
		},
		Backup: backupConfigDTO{
			DataDir:         base.Backup.DataDir,
			MaxConcurrency:  base.Backup.MaxConcurrency,
			RequestInterval: base.Backup.RequestInterval.String(),
			RepoTimeout:     base.Backup.RepoTimeout.String(),
		},
		Accounts: []accountConfigDTO{},
		Sources: []sourceConfigDTO{
			{
				ID:        "task-1",
				Name:      "My Task",
				AccountID: "deleted-acct",
				Type:      "github",
			},
		},
	}
	next, err := payloadToConfig(base, payload)
	if err != nil {
		t.Fatalf("payloadToConfig unexpected parse error: %v", err)
	}
	if len(next.Accounts) != 0 {
		t.Fatalf("payloadToConfig must not silently recreate deleted accounts, got %+v", next.Accounts)
	}
	if err := config.ValidateStruct(&next); err == nil || !strings.Contains(err.Error(), "does not reference a configured account") {
		t.Fatalf("expected dangling account_id validation error, got: %v", err)
	}
}

func TestErrorMentionsSourceBoundary(t *testing.T) {
	errMsg := "discovery circuit breaker for gh-work: HTTP 401"
	if errorMentionsSource(errMsg, "gh") {
		t.Fatal("prefix source ID 'gh' must not match 'gh-work'")
	}
	if !errorMentionsSource(errMsg, "gh-work") {
		t.Fatal("exact source ID 'gh-work' should match")
	}
}
