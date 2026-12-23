package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
)

// ErrReadOnlyConfig signals that the config file cannot be modified at runtime.
var ErrReadOnlyConfig = errors.New("configuration file is mounted read-only")

type ProbeRequest struct {
	SourceID        string   `json:"source_id"`
	AccountID       string   `json:"account_id,omitempty"`
	Type            string   `json:"type"`
	BaseURL         string   `json:"base_url"`
	TokenEnv        string   `json:"token_env"`
	Token           string   `json:"token"`
	Affiliation     string   `json:"affiliation"`
	Orgs            []string `json:"orgs"`
	IncludeForks    *bool    `json:"include_forks"`
	IncludeArchived *bool    `json:"include_archived"`
}

type ProbeRepo struct {
	ID          string     `json:"id"`
	Owner       string     `json:"owner"`
	Name        string     `json:"name"`
	FullName    string     `json:"full_name"`
	Private     bool       `json:"private"`
	Fork        bool       `json:"fork"`
	Archived    bool       `json:"archived"`
	HasWiki     bool       `json:"has_wiki"`
	Description string     `json:"description,omitempty"`
	PushedAt    *time.Time `json:"pushed_at,omitempty"`
}

type ProbeAccount struct {
	Username string `json:"username,omitempty"`
	Email    string `json:"email,omitempty"`
	Name     string `json:"name,omitempty"`
}

type ProbeResult struct {
	Repos   []ProbeRepo   `json:"repos"`
	Account *ProbeAccount `json:"account,omitempty"`
}

// ConfigController bridges live configuration reading, probing, saving and hot-reloading.
type ConfigController interface {
	Config() config.Config
	ConfigPath() string
	Writable() bool
	Apply(ctx context.Context, next config.Config, secrets map[string]string) error
	ProbeSource(ctx context.Context, req ProbeRequest) (ProbeResult, error)
	ProbeTarget(ctx context.Context, req TargetProbeRequest) (TargetProbeResult, error)
}

type TargetProbeRequest struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	BaseURL       string   `json:"base_url"`
	TargetOwner   string   `json:"target_owner"`
	Visibility    string   `json:"visibility"`
	TokenEnv      string   `json:"token_env"`
	Token         string   `json:"token,omitempty"`
	ClientSecret  string   `json:"client_secret,omitempty"`
	Mode          string   `json:"mode"`
	Remote        string   `json:"remote"`
	BackupDir     string   `json:"backup_dir"`
	ExtraFlags    []string `json:"extra_flags"`
	RemotePath    string   `json:"remote_path"`
	Endpoint      string   `json:"endpoint"`
	Bucket        string   `json:"bucket"`
	Region        string   `json:"region"`
	AccessKey     string   `json:"access_key"`
	Username      string   `json:"username"`
	OAuthClientID string   `json:"oauth_client_id"`
}
type TargetProbeResult struct {
	OK      bool   `json:"ok"`
	Account string `json:"account,omitempty"`
	Message string `json:"message"`
}

type sourceConfigDTO struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	AccountID       string   `json:"account_id"`
	Type            string   `json:"type"`
	BaseURL         string   `json:"base_url"`
	TokenEnv        string   `json:"token_env"`
	TokenConfigured bool     `json:"token_configured"`
	TokenSource     string   `json:"token_source"`
	Affiliation     string   `json:"affiliation"`
	Orgs            []string `json:"orgs"`
	ExcludeOrgs     []string `json:"exclude_orgs"`
	Include         []string `json:"include"`
	Exclude         []string `json:"exclude"`
	IncludeForks    bool     `json:"include_forks"`
	IncludeArchived bool     `json:"include_archived"`
	IncludeWikis    bool     `json:"include_wikis"`
	IncludeGists    bool     `json:"include_gists"`
	IncludeStarred  bool     `json:"include_starred"`
	IncludeLFS      bool     `json:"include_lfs"`
	Targets         []string `json:"targets"`
}

type accountConfigDTO struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	BaseURL         string `json:"base_url"`
	TokenEnv        string `json:"token_env"`
	TokenConfigured bool   `json:"token_configured"`
	TokenSource     string `json:"token_source"`
}

type targetConfigDTO struct {
	Name                   string   `json:"name"`
	ID                     string   `json:"id"`
	Type                   string   `json:"type"`
	Mode                   string   `json:"mode"`
	Remote                 string   `json:"remote"`
	BackupDir              string   `json:"backup_dir"`
	ExtraFlags             []string `json:"extra_flags"`
	BaseURL                string   `json:"base_url"`
	TokenEnv               string   `json:"token_env"`
	TokenConfigured        bool     `json:"token_configured"`
	TokenSource            string   `json:"token_source"`
	TargetOwner            string   `json:"target_owner"`
	Visibility             string   `json:"visibility"`
	RemotePath             string   `json:"remote_path"`
	Endpoint               string   `json:"endpoint"`
	Bucket                 string   `json:"bucket"`
	Region                 string   `json:"region"`
	AccessKey              string   `json:"access_key"`
	Username               string   `json:"username"`
	OAuthAccount           string   `json:"oauth_account"`
	OAuthClientID          string   `json:"oauth_client_id"`
	ClientSecretConfigured bool     `json:"client_secret_configured"`
	Timeout                string   `json:"timeout"`
}

type backupConfigDTO struct {
	DataDir             string `json:"data_dir"`
	MaxConcurrency      int    `json:"max_concurrency"`
	RequestInterval     string `json:"request_interval"`
	RepoTimeout         string `json:"repo_timeout"`
	MinFreeDiskMB       int64  `json:"min_free_disk_mb"`
	SkipUnchanged       bool   `json:"skip_unchanged"`
	ForceRefreshEvery   string `json:"force_refresh_every"`
	PruneRefs           bool   `json:"prune_refs"`
	OrphanRepos         string `json:"orphan_repos"`
	VerifyOnFull        bool   `json:"verify_on_full"`
	RepairAfterFailures int    `json:"repair_after_failures"`
}

type scheduleConfigDTO struct {
	Enabled      bool   `json:"enabled"`
	Cron         string `json:"cron"`
	RunOnStartup bool   `json:"run_on_startup"`
}

type heartbeatConfigDTO struct {
	URL        string `json:"url"`
	FailureURL string `json:"failure_url"`
}

type webhookConfigDTO struct {
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url"`
	OnFailureOnly bool   `json:"on_failure_only"`
}

type notificationsConfigDTO struct {
	Webhook webhookConfigDTO `json:"webhook"`
}

type configResponseDTO struct {
	Writable      bool                   `json:"writable"`
	ConfigPath    string                 `json:"config_path"`
	Sources       []sourceConfigDTO      `json:"sources"`
	Accounts      []accountConfigDTO     `json:"accounts"`
	Targets       []targetConfigDTO      `json:"targets"`
	Backup        backupConfigDTO        `json:"backup"`
	Schedule      scheduleConfigDTO      `json:"schedule"`
	Heartbeat     heartbeatConfigDTO     `json:"heartbeat"`
	Notifications notificationsConfigDTO `json:"notifications"`
	YAML          string                 `json:"yaml"`
}

type configUpdatePayload struct {
	Sources       []sourceConfigDTO      `json:"sources"`
	Accounts      []accountConfigDTO     `json:"accounts"`
	Targets       []targetConfigDTO      `json:"targets"`
	Backup        backupConfigDTO        `json:"backup"`
	Schedule      scheduleConfigDTO      `json:"schedule"`
	Heartbeat     heartbeatConfigDTO     `json:"heartbeat"`
	Notifications notificationsConfigDTO `json:"notifications"`
	Secrets       map[string]string      `json:"secrets,omitempty"`
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return append([]string(nil), s...)
}

func buildConfigResponse(ctrl ConfigController) configResponseDTO {
	cfg := ctrl.Config()
	accounts := make([]accountConfigDTO, 0, len(cfg.Accounts)+len(cfg.Sources))
	accountIDs := make(map[string]bool, len(cfg.Accounts)+len(cfg.Sources))
	for _, a := range cfg.Accounts {
		tokSrc := a.TokenSource
		if tokSrc == "" {
			if a.Token != "" {
				tokSrc = "env"
			} else {
				tokSrc = "none"
			}
		}
		accounts = append(accounts, accountConfigDTO{ID: a.ID, Name: a.Name, Type: a.Type, BaseURL: a.BaseURL, TokenEnv: a.TokenEnv, TokenConfigured: a.Token != "" || config.ManagedSecretExists(cfg.Backup.DataDir, "account", a.ID), TokenSource: tokSrc})
		accountIDs[a.ID] = true
	}
	sources := make([]sourceConfigDTO, 0, len(cfg.Sources))
	for _, s := range cfg.Sources {
		forks := s.IncludeForks == nil || *s.IncludeForks
		archived := s.IncludeArchived == nil || *s.IncludeArchived
		tokSrc := s.TokenSource
		if tokSrc == "" {
			if s.Token != "" {
				tokSrc = "env"
			} else {
				tokSrc = "none"
			}
		}
		accountID := s.AccountID
		if accountID == "" && !accountIDs[s.ID] {
			accountID = s.ID
			accounts = append(accounts, accountConfigDTO{ID: s.ID, Name: s.Name, Type: s.Type, BaseURL: s.BaseURL, TokenEnv: s.TokenEnv, TokenConfigured: s.Token != "", TokenSource: tokSrc})
			accountIDs[s.ID] = true
		}
		sources = append(sources, sourceConfigDTO{
			ID:              s.ID,
			Name:            s.Name,
			AccountID:       accountID,
			Type:            s.Type,
			BaseURL:         s.BaseURL,
			TokenEnv:        s.TokenEnv,
			TokenConfigured: s.Token != "",
			TokenSource:     tokSrc,
			Affiliation:     s.Affiliation,
			Orgs:            nonNilSlice(s.Orgs),
			ExcludeOrgs:     nonNilSlice(s.ExcludeOrgs),
			Include:         nonNilSlice(s.Include),
			Exclude:         nonNilSlice(s.Exclude),
			IncludeForks:    forks,
			IncludeArchived: archived,
			IncludeWikis:    s.IncludeWikis,
			IncludeGists:    s.IncludeGists,
			IncludeStarred:  s.IncludeStarred,
			IncludeLFS:      s.IncludeLFS,
			Targets:         nonNilSlice(s.Targets),
		})
	}
	targets := make([]targetConfigDTO, 0, len(cfg.Targets))
	for _, t := range cfg.Targets {
		tokSrc := t.TokenSource
		if tokSrc == "" {
			if t.Token != "" {
				tokSrc = "env"
			} else {
				tokSrc = "none"
			}
		}
		targets = append(targets, targetConfigDTO{
			ID:              t.ID,
			Name:            t.Name,
			Type:            t.Type,
			Mode:            t.Mode,
			Remote:          t.Remote,
			BackupDir:       t.BackupDir,
			ExtraFlags:      nonNilSlice(t.ExtraFlags),
			BaseURL:         t.BaseURL,
			TokenEnv:        t.TokenEnv,
			TokenConfigured: t.Token != "" || config.ManagedSecretExists(cfg.Backup.DataDir, "target", t.ID),
			TokenSource:     tokSrc,
			TargetOwner:     t.TargetOwner,
			Visibility:      t.Visibility,
			RemotePath:      t.RemotePath, Endpoint: t.Endpoint, Bucket: t.Bucket, Region: t.Region, AccessKey: t.AccessKey, Username: t.Username, OAuthAccount: t.OAuthAccount, OAuthClientID: t.OAuthClientID, ClientSecretConfigured: t.ClientSecret != "" || config.ManagedClientSecretExists(cfg.Backup.DataDir, t.ID),
			Timeout: t.Timeout.String(),
		})
	}
	rawYAML, _ := config.MarshalYAML(cfg)
	return configResponseDTO{
		Writable:   ctrl.Writable(),
		ConfigPath: ctrl.ConfigPath(),
		Sources:    sources,
		Accounts:   accounts,
		Targets:    targets,
		Backup: backupConfigDTO{
			DataDir:             cfg.Backup.DataDir,
			MaxConcurrency:      cfg.Backup.MaxConcurrency,
			RequestInterval:     cfg.Backup.RequestInterval.String(),
			RepoTimeout:         cfg.Backup.RepoTimeout.String(),
			MinFreeDiskMB:       cfg.Backup.MinFreeDiskMB,
			SkipUnchanged:       cfg.Backup.SkipUnchanged,
			ForceRefreshEvery:   cfg.Backup.ForceRefreshEvery.String(),
			PruneRefs:           cfg.Backup.PruneRefs,
			OrphanRepos:         cfg.Backup.OrphanRepos,
			VerifyOnFull:        cfg.Backup.VerifyOnFull,
			RepairAfterFailures: cfg.Backup.RepairAfterFailures,
		},
		Schedule: scheduleConfigDTO{
			Enabled:      cfg.Schedule.Enabled,
			Cron:         cfg.Schedule.Cron,
			RunOnStartup: cfg.Schedule.RunOnStartup,
		},
		Heartbeat: heartbeatConfigDTO{
			URL:        cfg.Heartbeat.URL,
			FailureURL: cfg.Heartbeat.FailureURL,
		},
		Notifications: notificationsConfigDTO{
			Webhook: webhookConfigDTO{
				Enabled:       cfg.Notifications.Webhook.Enabled,
				URL:           cfg.Notifications.Webhook.URL,
				OnFailureOnly: cfg.Notifications.Webhook.OnFailureOnly,
			},
		},
		YAML: string(rawYAML),
	}
}

func payloadToConfig(base config.Config, p configUpdatePayload) (config.Config, error) {
	reqInterval, err := time.ParseDuration(strings.TrimSpace(p.Backup.RequestInterval))
	if err != nil {
		return config.Config{}, errors.New("backup.request_interval must be a valid duration (e.g. 2s)")
	}
	repoTimeout, err := time.ParseDuration(strings.TrimSpace(p.Backup.RepoTimeout))
	if err != nil {
		return config.Config{}, errors.New("backup.repo_timeout must be a valid duration (e.g. 15m)")
	}
	var forceRefresh time.Duration
	if raw := strings.TrimSpace(p.Backup.ForceRefreshEvery); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return config.Config{}, errors.New("backup.force_refresh_every must be a valid duration (e.g. 168h)")
		}
		forceRefresh = d
	}

	accounts := make([]config.Account, 0, len(p.Accounts))
	accountByID := make(map[string]config.Account, len(p.Accounts))
	for _, a := range p.Accounts {
		acct := config.Account{ID: strings.TrimSpace(a.ID), Name: strings.TrimSpace(a.Name), Type: strings.TrimSpace(a.Type), BaseURL: strings.TrimSpace(a.BaseURL), TokenEnv: strings.TrimSpace(a.TokenEnv)}
		accounts = append(accounts, acct)
		accountByID[acct.ID] = acct
	}
	sources := make([]config.Source, 0, len(p.Sources))
	for _, s := range p.Sources {
		forks := s.IncludeForks
		archived := s.IncludeArchived
		acctID := strings.TrimSpace(s.AccountID)
		srcType := strings.TrimSpace(s.Type)
		if acct, ok := accountByID[acctID]; ok && acctID != "" {
			srcType = acct.Type
		}
		aff := strings.TrimSpace(s.Affiliation)
		if srcType != "github" {
			aff = ""
		}
		sources = append(sources, config.Source{
			ID:              strings.TrimSpace(s.ID),
			Name:            strings.TrimSpace(s.Name),
			AccountID:       acctID,
			Type:            strings.TrimSpace(s.Type),
			BaseURL:         strings.TrimSpace(s.BaseURL),
			TokenEnv:        strings.TrimSpace(s.TokenEnv),
			Affiliation:     aff,
			Orgs:            cleanList(s.Orgs),
			ExcludeOrgs:     cleanList(s.ExcludeOrgs),
			Include:         cleanList(s.Include),
			Exclude:         cleanList(s.Exclude),
			IncludeForks:    &forks,
			IncludeArchived: &archived,
			IncludeWikis:    s.IncludeWikis,
			IncludeGists:    s.IncludeGists,
			IncludeStarred:  s.IncludeStarred,
			IncludeLFS:      s.IncludeLFS,
			Targets:         cleanList(s.Targets),
		})
	}

	targets := make([]config.Target, 0, len(p.Targets))
	for _, t := range p.Targets {
		var timeout time.Duration
		if raw := strings.TrimSpace(t.Timeout); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return config.Config{}, errors.New("target timeout must be a valid duration (e.g. 15m)")
			}
			timeout = d
		}
		targets = append(targets, config.Target{
			ID:          strings.TrimSpace(t.ID),
			Name:        strings.TrimSpace(t.Name),
			Type:        strings.TrimSpace(t.Type),
			Mode:        strings.TrimSpace(t.Mode),
			Remote:      strings.TrimSpace(t.Remote),
			BackupDir:   strings.TrimSpace(t.BackupDir),
			ExtraFlags:  cleanList(t.ExtraFlags),
			BaseURL:     strings.TrimSpace(t.BaseURL),
			TokenEnv:    strings.TrimSpace(t.TokenEnv),
			TargetOwner: strings.TrimSpace(t.TargetOwner),
			Visibility:  strings.TrimSpace(t.Visibility),
			RemotePath:  strings.TrimSpace(t.RemotePath), Endpoint: strings.TrimSpace(t.Endpoint), Bucket: strings.TrimSpace(t.Bucket), Region: strings.TrimSpace(t.Region), AccessKey: strings.TrimSpace(t.AccessKey), Username: t.Username, OAuthAccount: strings.TrimSpace(t.OAuthAccount), OAuthClientID: strings.TrimSpace(t.OAuthClientID),
			Timeout: timeout,
		})
	}

	// Preserve immutable runtime bindings (data_dir, http bind/token, log settings).
	next := config.Config{
		Accounts: accounts,
		Sources:  sources,
		Targets:  targets,
		Backup: config.Backup{
			DataDir:             base.Backup.DataDir,
			MaxConcurrency:      p.Backup.MaxConcurrency,
			RequestInterval:     reqInterval,
			RepoTimeout:         repoTimeout,
			MinFreeDiskMB:       p.Backup.MinFreeDiskMB,
			SkipUnchanged:       p.Backup.SkipUnchanged,
			ForceRefreshEvery:   forceRefresh,
			PruneRefs:           p.Backup.PruneRefs,
			OrphanRepos:         strings.TrimSpace(p.Backup.OrphanRepos),
			VerifyOnFull:        p.Backup.VerifyOnFull,
			RepairAfterFailures: p.Backup.RepairAfterFailures,
		},
		Schedule: config.Schedule{
			Enabled:      p.Schedule.Enabled,
			Cron:         strings.TrimSpace(p.Schedule.Cron),
			RunOnStartup: p.Schedule.RunOnStartup,
		},
		HTTP: base.HTTP,
		Heartbeat: config.Heartbeat{
			URL:        strings.TrimSpace(p.Heartbeat.URL),
			FailureURL: strings.TrimSpace(p.Heartbeat.FailureURL),
		},
		Log: base.Log,
		Notifications: config.Notifications{
			Webhook: config.Webhook{
				Enabled:       p.Notifications.Webhook.Enabled,
				URL:           strings.TrimSpace(p.Notifications.Webhook.URL),
				OnFailureOnly: p.Notifications.Webhook.OnFailureOnly,
			},
		},
	}
	return next, nil
}

func cleanList(in []string) []string {
	var out []string
	for _, item := range in {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (h *handlers) getConfig(w http.ResponseWriter, req *http.Request) {
	if ok, _ := h.requireAuth(w, req); !ok {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "config management is not enabled"})
		return
	}
	respond(w, http.StatusOK, buildConfigResponse(h.configCtrl))
}

func (h *handlers) exportConfig(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "config management is not enabled"})
		return
	}
	var payload configUpdatePayload
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid configuration payload"})
		return
	}
	next, err := payloadToConfig(h.configCtrl.Config(), payload)
	if err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := config.ValidateStruct(&next); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	raw, err := config.MarshalYAML(next)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": "failed to render YAML"})
		return
	}
	respond(w, http.StatusOK, map[string]string{"yaml": string(raw)})
}

func (h *handlers) putConfig(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "config management is not enabled"})
		return
	}
	var payload configUpdatePayload
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid configuration payload"})
		return
	}
	next, err := payloadToConfig(h.configCtrl.Config(), payload)
	if err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := h.configCtrl.Apply(req.Context(), next, payload.Secrets); err != nil {
		var conflict *backup.ConflictError
		switch {
		case errors.Is(err, ErrReadOnlyConfig):
			respond(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		case errors.As(err, &conflict):
			respond(w, http.StatusConflict, conflict)
		default:
			respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return
	}
	respond(w, http.StatusOK, buildConfigResponse(h.configCtrl))
}

func (h *handlers) probeSource(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "source probing is not enabled"})
		return
	}
	var payload ProbeRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid probe request"})
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	probeCtx, cancel := context.WithTimeout(req.Context(), 25*time.Second)
	defer cancel()
	result, err := h.configCtrl.ProbeSource(probeCtx, payload)
	if err != nil {
		msg := err.Error()
		if payload.Token != "" {
			msg = strings.ReplaceAll(msg, payload.Token, "[REDACTED]")
		}
		respond(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	repos := result.Repos
	sort.Slice(repos, func(i, j int) bool {
		return strings.ToLower(repos[i].FullName) < strings.ToLower(repos[j].FullName)
	})
	if repos == nil {
		repos = []ProbeRepo{}
	}
	resp := map[string]any{
		"count": len(repos),
		"repos": repos,
	}
	if result.Account != nil && (result.Account.Username != "" || result.Account.Email != "" || result.Account.Name != "") {
		resp["account"] = result.Account
	}
	respond(w, http.StatusOK, resp)
}

func (h *handlers) probeTarget(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "config management is not enabled"})
		return
	}
	var payload TargetProbeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 16*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil || dec.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid target probe payload"})
		return
	}
	if strings.EqualFold(strings.TrimSpace(payload.TokenEnv), "API_TOKEN") {
		respond(w, http.StatusBadRequest, map[string]string{"error": "API_TOKEN cannot be used as a target credential"})
		return
	}
	if payload.Token == "" && payload.ID != "" && payload.Type != "rclone" {
		cfg := h.configCtrl.Config()
		for _, t := range cfg.Targets {
			if t.ID == payload.ID {
				payload.Token = t.Token
				if payload.ClientSecret == "" {
					payload.ClientSecret = t.ClientSecret
				}
				break
			}
		}
		if payload.Token == "" {
			tmp := config.Target{ID: payload.ID, Type: payload.Type, TokenEnv: payload.TokenEnv}
			payload.Token, _, _ = config.ReadTargetSecret(cfg.Backup.DataDir, &tmp)
		}
	}
	if strings.HasPrefix(payload.Token, "oauth_ref:") {
		// Non-destructive peek: probing must never consume oauth_ref or write secrets to disk.
		bundle, e := PeekOAuthReference(strings.TrimPrefix(payload.Token, "oauth_ref:"), payload.Type)
		if e != nil {
			respond(w, http.StatusBadRequest, map[string]string{"error": e.Error()})
			return
		}
		payload.Token = bundle.Token
		if payload.ClientSecret == "" {
			payload.ClientSecret = bundle.ClientSecret
		}
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	ctx, cancel := context.WithTimeout(req.Context(), 25*time.Second)
	defer cancel()
	result, err := h.configCtrl.ProbeTarget(ctx, payload)
	if err != nil {
		msg := err.Error()
		for _, secret := range []string{payload.Token, payload.ClientSecret} {
			if secret != "" {
				msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
			}
		}
		respond(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	respond(w, http.StatusOK, result)
}

func (h *handlers) revealSecret(w http.ResponseWriter, req *http.Request) {
	ok, viaCookie := h.requireAuth(w, req)
	if !ok {
		return
	}
	if viaCookie && !checkCSRF(w, req) {
		return
	}
	if h.configCtrl == nil {
		respond(w, http.StatusNotImplemented, map[string]string{"error": "config management is not enabled"})
		return
	}
	var payload struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid secret reveal request"})
		return
	}
	kind := strings.TrimSpace(payload.Kind)
	id := strings.TrimSpace(payload.ID)
	cfg := h.configCtrl.Config()

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	switch kind {
	case "account":
		for _, a := range cfg.Accounts {
			if a.ID == id {
				secret, src := a.Token, a.TokenSource
				if secret == "" {
					secret, src, _ = config.ReadTokenWithSource(cfg.Backup.DataDir, "account", a.ID, a.TokenEnv)
				}
				respond(w, http.StatusOK, map[string]string{"token": secret, "source": src})
				return
			}
		}
		for _, s := range cfg.Sources {
			if s.ID == id {
				respond(w, http.StatusOK, map[string]string{"token": s.Token, "source": s.TokenSource})
				return
			}
		}
		respond(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case "source":
		for _, s := range cfg.Sources {
			if s.ID == id {
				src := s.TokenSource
				if src == "" && s.Token != "" {
					src = "env"
				}
				respond(w, http.StatusOK, map[string]string{
					"token":  s.Token,
					"source": src,
				})
				return
			}
		}
		respond(w, http.StatusNotFound, map[string]string{"error": "source not found"})
	case "target":
		for _, t := range cfg.Targets {
			if t.ID == id {
				src := t.TokenSource
				secret := t.Token
				if secret == "" {
					secret, _, _ = config.ReadTargetSecret(cfg.Backup.DataDir, &t)
				}
				clientSecret := t.ClientSecret
				if clientSecret == "" {
					clientSecret, _, _ = config.ReadClientSecret(cfg.Backup.DataDir, t.ID, t.Type, t.TokenEnv)
				}
				if src == "" && t.Token != "" {
					src = "env"
				}
				respond(w, http.StatusOK, map[string]string{
					"token":                secret,
					"source":               src,
					"client_secret":        clientSecret,
					"client_secret_source": t.ClientSecretSource,
				})
				return
			}
		}
		respond(w, http.StatusNotFound, map[string]string{"error": "target not found"})
	default:
		respond(w, http.StatusBadRequest, map[string]string{"error": "kind must be source or target"})
	}
}
