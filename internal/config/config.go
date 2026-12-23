// Package config loads and validates the YAML configuration.
package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target/rclone"
	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Accounts      []Account     `yaml:"accounts,omitempty"`
	Sources       []Source      `yaml:"sources"`
	Backup        Backup        `yaml:"backup"`
	Schedule      Schedule      `yaml:"schedule"`
	HTTP          HTTP          `yaml:"http"`
	Heartbeat     Heartbeat     `yaml:"heartbeat"`
	Log           Log           `yaml:"log"`
	Targets       []Target      `yaml:"targets"`
	Notifications Notifications `yaml:"notifications"`
}

type Account struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name,omitempty"`
	Type        string `yaml:"type"`
	BaseURL     string `yaml:"base_url,omitempty"`
	TokenEnv    string `yaml:"token_env,omitempty"`
	Token       string `yaml:"-" json:"-"`
	TokenSource string `yaml:"-" json:"-"`
}

type Target struct {
	Name               string        `yaml:"name,omitempty"`
	ID                 string        `yaml:"id"`
	Type               string        `yaml:"type"`
	Mode               string        `yaml:"mode"`
	Remote             string        `yaml:"remote"`
	BackupDir          string        `yaml:"backup_dir"`
	ExtraFlags         []string      `yaml:"extra_flags"`
	BaseURL            string        `yaml:"base_url"`
	TokenEnv           string        `yaml:"token_env"`
	TargetOwner        string        `yaml:"target_owner,omitempty"`
	Visibility         string        `yaml:"visibility,omitempty"`
	RemotePath         string        `yaml:"remote_path,omitempty"`
	Endpoint           string        `yaml:"endpoint,omitempty"`
	Bucket             string        `yaml:"bucket,omitempty"`
	Region             string        `yaml:"region,omitempty"`
	AccessKey          string        `yaml:"access_key,omitempty"`
	Username           string        `yaml:"username,omitempty"`
	OAuthAccount       string        `yaml:"oauth_account,omitempty"`
	OAuthClientID      string        `yaml:"oauth_client_id,omitempty"`
	Timeout            time.Duration `yaml:"timeout,omitempty"`
	Token              string        `yaml:"-" json:"-"`
	TokenSource        string        `yaml:"-" json:"-"`
	ClientSecret       string        `yaml:"-" json:"-"`
	ClientSecretSource string        `yaml:"-" json:"-"`
}

type Source struct {
	Name            string   `yaml:"name,omitempty"`
	AccountID       string   `yaml:"account_id,omitempty"`
	BaseURL         string   `yaml:"base_url,omitempty"`
	ExcludeOrgs     []string `yaml:"exclude_orgs,omitempty"`
	Include         []string `yaml:"include,omitempty"`
	Exclude         []string `yaml:"exclude,omitempty"`
	IncludeWikis    bool     `yaml:"include_wikis,omitempty"`
	IncludeGists    bool     `yaml:"include_gists,omitempty"`
	IncludeStarred  bool     `yaml:"include_starred,omitempty"`
	IncludeLFS      bool     `yaml:"include_lfs,omitempty"`
	ID              string   `yaml:"id"`
	Type            string   `yaml:"type"`
	TokenEnv        string   `yaml:"token_env,omitempty"`
	Affiliation     string   `yaml:"affiliation,omitempty"`
	Orgs            []string `yaml:"orgs,omitempty"`
	IncludeForks    *bool    `yaml:"include_forks,omitempty"`
	IncludeArchived *bool    `yaml:"include_archived,omitempty"`
	Targets         []string `yaml:"targets,omitempty"`
	Token           string   `yaml:"-" json:"-"`
	TokenSource     string   `yaml:"-" json:"-"`
}

func (s Source) Filter() source.Filter {
	return source.Filter{IncludeForks: *s.IncludeForks, IncludeArchived: *s.IncludeArchived, Include: s.Include, Exclude: s.Exclude, ExcludeOrgs: s.ExcludeOrgs}
}

type Backup struct {
	VerifyOnFull        bool          `yaml:"verify_on_full"`
	RepairAfterFailures int           `yaml:"repair_after_failures"`
	DataDir             string        `yaml:"data_dir"`
	MaxConcurrency      int           `yaml:"max_concurrency"`
	RequestInterval     time.Duration `yaml:"request_interval"`
	RepoTimeout         time.Duration `yaml:"repo_timeout"`
	MinFreeDiskMB       int64         `yaml:"min_free_disk_mb"`
	SkipUnchanged       bool          `yaml:"skip_unchanged"`
	ForceRefreshEvery   time.Duration `yaml:"force_refresh_every"`
	PruneRefs           bool          `yaml:"prune_refs"`
	OrphanRepos         string        `yaml:"orphan_repos"`
}

type Schedule struct {
	Enabled      bool   `yaml:"enabled"`
	Cron         string `yaml:"cron"`
	RunOnStartup bool   `yaml:"run_on_startup"`
}

func (s Schedule) Parse() (cron.Schedule, error) {
	spec := strings.TrimSpace(s.Cron)
	// cron v3.0.1 expects a space after a timezone prefix.
	if (strings.HasPrefix(spec, "TZ=") || strings.HasPrefix(spec, "CRON_TZ=")) && !strings.Contains(spec, " ") {
		return nil, errors.New("timezone prefix must be followed by a cron expression")
	}
	return cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(spec)
}

type HTTP struct {
	Enabled  bool   `yaml:"enabled"`
	BindAddr string `yaml:"bind_addr"`
	Token    string `yaml:"-" json:"-"`
}

type Heartbeat struct {
	URL        string `yaml:"url"`
	FailureURL string `yaml:"failure_url"`
}

type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type Notifications struct {
	Webhook Webhook `yaml:"webhook"`
}

type Webhook struct {
	Enabled       bool   `yaml:"enabled"`
	URL           string `yaml:"url"`
	OnFailureOnly bool   `yaml:"on_failure_only"`
}

var (
	idPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	envPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer file.Close()
	return Decode(file)
}

func Decode(r io.Reader) (Config, error) {
	cfg := Config{
		Backup:   Backup{DataDir: "/data", MaxConcurrency: 1, RequestInterval: 2 * time.Second, RepoTimeout: 15 * time.Minute, MinFreeDiskMB: 1024, SkipUnchanged: true, ForceRefreshEvery: 168 * time.Hour, OrphanRepos: "keep", VerifyOnFull: true, RepairAfterFailures: 3},
		Schedule: Schedule{Enabled: true, Cron: "0 3 * * *", RunOnStartup: true},
		HTTP:     HTTP{Enabled: true, BindAddr: "0.0.0.0:8080"},
		Log:      Log{Level: "info", Format: "text"},
	}
	cfg.Notifications.Webhook.OnFailureOnly = true
	decoder := yaml.NewDecoder(r)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		// yaml.TypeError may include scalar contents such as accidentally pasted credentials.
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) {
			return Config{}, errors.New("invalid configuration fields or values; use the config schema and set credentials through environment variables")
		}
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("configuration must contain exactly one YAML document")
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	if err := resolveAllTokens(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (cfg *Config) validate() error {
	targetIDs, err := cfg.validateTargets()
	if err != nil {
		return err
	}
	accountByID := make(map[string]*Account, len(cfg.Accounts))
	for i := range cfg.Accounts {
		a := &cfg.Accounts[i]
		if !idPattern.MatchString(a.ID) || accountByID[a.ID] != nil {
			return fmt.Errorf("accounts[%d].id must be a unique identifier containing only letters, digits, underscores or hyphens", i)
		}
		if strings.ContainsFunc(a.Name, unicode.IsControl) || len([]rune(a.Name)) > 120 {
			return fmt.Errorf("account %q: name must not contain control characters or exceed 120 characters", a.ID)
		}
		switch a.Type {
		case "github":
			if a.BaseURL != "" {
				return fmt.Errorf("account %q: base_url is supported for gitea and forgejo", a.ID)
			}
			if a.TokenEnv == "" {
				a.TokenEnv = "GITHUB_TOKEN"
			}
		case "gitea", "forgejo":
			if _, err := source.CleanURL(a.BaseURL); err != nil {
				return fmt.Errorf("account %q: base_url: %w", a.ID, err)
			}
			if a.TokenEnv == "" {
				a.TokenEnv = "GITEA_TOKEN"
			}
		default:
			return fmt.Errorf("account %q: type must be github, gitea or forgejo", a.ID)
		}
		if !validTokenEnv(a.TokenEnv) {
			return fmt.Errorf("account %q: token_env must name a token environment variable, without the _FILE suffix", a.ID)
		}
		accountByID[a.ID] = a
	}
	ids := make(map[string]bool)
	for i := range cfg.Sources {
		s := &cfg.Sources[i]
		if strings.ContainsFunc(s.Name, unicode.IsControl) || len([]rune(s.Name)) > 120 {
			return fmt.Errorf("source %q: name must not contain control characters or exceed 120 characters", s.ID)
		}
		if !idPattern.MatchString(s.ID) || ids[s.ID] {
			return fmt.Errorf("sources[%d].id must be a unique identifier containing only letters, digits, underscores or hyphens", i)
		}
		ids[s.ID] = true
		if s.AccountID != "" {
			acct := accountByID[s.AccountID]
			if acct == nil {
				return fmt.Errorf("source %q: account_id %q does not reference a configured account", s.ID, s.AccountID)
			}
			s.Type, s.BaseURL, s.TokenEnv = acct.Type, acct.BaseURL, acct.TokenEnv
		}
		switch s.Type {
		case "github":
			if s.BaseURL != "" {
				return fmt.Errorf("source %q: base_url is supported for gitea and forgejo", s.ID)
			}
			if s.TokenEnv == "" {
				s.TokenEnv = "GITHUB_TOKEN"
			}
		case "gitea", "forgejo":
			if _, err := source.CleanURL(s.BaseURL); err != nil {
				return fmt.Errorf("source %q: base_url: %w", s.ID, err)
			}
			if s.TokenEnv == "" {
				s.TokenEnv = "GITEA_TOKEN"
			}
			if s.Affiliation != "" || s.IncludeGists || s.IncludeStarred {
				return fmt.Errorf("source %q: affiliation, include_gists and include_starred are GitHub options", s.ID)
			}
		default:
			return fmt.Errorf("source %q: type must be github, gitea or forgejo", s.ID)
		}
		if !validTokenEnv(s.TokenEnv) {
			return fmt.Errorf("source %q: token_env must name a token environment variable, without the _FILE suffix", s.ID)
		}
		for _, names := range [][]string{s.Orgs, s.ExcludeOrgs} {
			for _, name := range names {
				if !source.ValidSegment(name) {
					return fmt.Errorf("source %q: invalid orgs or exclude_orgs entry", s.ID)
				}
			}
		}
		for _, patterns := range [][]string{s.Include, s.Exclude} {
			for _, pattern := range patterns {
				if _, err := path.Match(pattern, ""); err != nil || pattern == "" {
					return fmt.Errorf("source %q: invalid include or exclude glob", s.ID)
				}
			}
		}
		seenTargets := make(map[string]bool)
		for _, id := range s.Targets {
			if !targetIDs[id] || seenTargets[id] {
				return fmt.Errorf("source %q: targets must reference unique configured target ids", s.ID)
			}
			seenTargets[id] = true
		}
		if s.Type == "github" {
			if s.Affiliation == "" {
				s.Affiliation = "owner"
			}
			affiliations := make(map[string]bool)
			parts := strings.Split(s.Affiliation, ",")
			for i, field := range parts {
				field = strings.TrimSpace(field)
				if (field != "owner" && field != "collaborator" && field != "organization_member") || affiliations[field] {
					return fmt.Errorf("source %q: invalid affiliation", s.ID)
				}
				parts[i] = field
				affiliations[field] = true
			}
			s.Affiliation = strings.Join(parts, ",")
		}
		if s.IncludeForks == nil {
			enabled := true
			s.IncludeForks = &enabled
		}
		if s.IncludeArchived == nil {
			enabled := true
			s.IncludeArchived = &enabled
		}
	}
	b := cfg.Backup
	if strings.TrimSpace(b.DataDir) == "" {
		return errors.New("backup.data_dir must not be empty")
	}
	if b.MaxConcurrency < 1 || b.MaxConcurrency > 5 {
		return errors.New("backup.max_concurrency must be between 1 and 5")
	}
	if b.RequestInterval < 0 || b.RepoTimeout <= 0 || b.ForceRefreshEvery <= 0 {
		return errors.New("backup.request_interval must be non-negative and timeout and refresh durations must be positive")
	}
	if b.MinFreeDiskMB < 0 {
		return errors.New("backup.min_free_disk_mb must be non-negative")
	}
	if b.OrphanRepos != "keep" && b.OrphanRepos != "archive" {
		return errors.New("backup.orphan_repos must be keep or archive")
	}
	if b.RepairAfterFailures < 0 {
		return errors.New("backup.repair_after_failures must be non-negative")
	}
	if _, err := cfg.Schedule.Parse(); err != nil {
		return errors.New("schedule.cron must be a valid five-field cron expression")
	}
	_, port, err := net.SplitHostPort(cfg.HTTP.BindAddr)
	n, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || n < 1 || n > 65535 {
		return errors.New("http.bind_addr must be a host:port address with a valid port")
	}
	for field, raw := range map[string]string{"heartbeat.url": cfg.Heartbeat.URL, "heartbeat.failure_url": cfg.Heartbeat.FailureURL, "notifications.webhook.url": cfg.Notifications.Webhook.URL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("%s must be an absolute HTTP(S) URL without user info or a fragment", field)
		}
	}
	if cfg.Notifications.Webhook.Enabled && cfg.Notifications.Webhook.URL == "" {
		return errors.New("notifications.webhook.url is required when enabled")
	}
	switch cfg.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return errors.New("log.level must be debug, info, warn or error")
	}
	if cfg.Log.Format != "text" && cfg.Log.Format != "json" {
		return errors.New("log.format must be text or json")
	}
	return nil
}

func (cfg *Config) validateTargets() (map[string]bool, error) {
	ids := make(map[string]bool)
	for i := range cfg.Targets {
		t := &cfg.Targets[i]
		if !idPattern.MatchString(t.ID) || ids[t.ID] {
			return nil, fmt.Errorf("targets[%d].id must be a unique identifier containing only letters, digits, underscores or hyphens", i)
		}
		ids[t.ID] = true
		if t.Timeout < 0 {
			return nil, fmt.Errorf("target %q: timeout must be non-negative", t.ID)
		}
		if t.Timeout == 0 {
			t.Timeout = cfg.Backup.RepoTimeout
		}
		if strings.ContainsFunc(t.Name, unicode.IsControl) || len([]rune(t.Name)) > 120 {
			return nil, fmt.Errorf("target %q: name must not contain control characters or exceed 120 characters", t.ID)
		}
		switch t.Type {
		case "rclone":
			if t.BaseURL != "" || t.TokenEnv != "" || t.TargetOwner != "" || t.Visibility != "" || t.RemotePath != "" || t.Endpoint != "" || t.Bucket != "" || t.Region != "" || t.AccessKey != "" || t.Username != "" || t.OAuthAccount != "" || t.OAuthClientID != "" {
				return nil, fmt.Errorf("target %q: unexpected Git platform options for rclone", t.ID)
			}
			if t.Mode == "" {
				t.Mode = "copy"
			}
			if err := rclone.Validate(t.Mode, t.Remote, t.BackupDir, t.ExtraFlags); err != nil {
				return nil, fmt.Errorf("target %q: %w", t.ID, err)
			}
		case "gitea", "forgejo":
			if t.RemotePath != "" || t.Endpoint != "" || t.Bucket != "" || t.Region != "" || t.AccessKey != "" || t.Username != "" || t.OAuthAccount != "" || t.OAuthClientID != "" {
				return nil, fmt.Errorf("target %q: unexpected target fields", t.ID)
			}
			if t.Mode != "" || t.Remote != "" || t.BackupDir != "" || len(t.ExtraFlags) != 0 {
				return nil, fmt.Errorf("target %q: unexpected rclone options", t.ID)
			}
			if _, err := source.CleanURL(t.BaseURL); err != nil {
				return nil, fmt.Errorf("target %q: base_url: %w", t.ID, err)
			}
			if t.TokenEnv == "" {
				t.TokenEnv = "GITEA_TOKEN"
			}
			if !validTokenEnv(t.TokenEnv) {
				return nil, fmt.Errorf("target %q: invalid token_env", t.ID)
			}
			if t.TargetOwner != "" && !source.ValidSegment(t.TargetOwner) {
				return nil, fmt.Errorf("target %q: invalid target_owner", t.ID)
			}
			if t.Visibility == "" {
				t.Visibility = "source"
			}
			if t.Visibility != "source" && t.Visibility != "private" {
				return nil, fmt.Errorf("target %q: visibility must be source or private", t.ID)
			}
		case "github", "gitlab":
			if t.Mode != "" || t.Remote != "" || t.BackupDir != "" || len(t.ExtraFlags) != 0 || t.RemotePath != "" || t.Endpoint != "" || t.Bucket != "" || t.Region != "" || t.AccessKey != "" || t.Username != "" || t.OAuthAccount != "" || t.OAuthClientID != "" {
				return nil, fmt.Errorf("target %q: unexpected storage options", t.ID)
			}
			if t.Type == "gitlab" {
				if t.BaseURL == "" {
					t.BaseURL = "https://gitlab.com"
				}
				if _, err := source.CleanURL(t.BaseURL); err != nil {
					return nil, fmt.Errorf("target %q: base_url: %w", t.ID, err)
				}
			} else if t.BaseURL != "" {
				return nil, fmt.Errorf("target %q: base_url is only supported for gitlab", t.ID)
			}
			if t.Type == "github" && t.TargetOwner != "" && !source.ValidSegment(t.TargetOwner) {
				return nil, fmt.Errorf("target %q: invalid target_owner", t.ID)
			}
			if t.TargetOwner != "" {
				for _, part := range strings.Split(t.TargetOwner, "/") {
					if !source.ValidSegment(part) {
						return nil, fmt.Errorf("target %q: invalid target_owner", t.ID)
					}
				}
			}
			if t.Visibility == "" {
				t.Visibility = "source"
			}
			if t.Visibility != "source" && t.Visibility != "private" {
				return nil, fmt.Errorf("target %q: visibility must be source or private", t.ID)
			}
			if t.TokenEnv == "" {
				if t.Type == "github" {
					t.TokenEnv = "GITHUB_TARGET_TOKEN"
				} else {
					t.TokenEnv = "GITLAB_TOKEN"
				}
			}
			if !validTokenEnv(t.TokenEnv) {
				return nil, fmt.Errorf("target %q: invalid token_env", t.ID)
			}
		case "gdrive", "onedrive", "dropbox", "aliyundrive", "s3", "webdav":
			if t.Remote != "" {
				return nil, fmt.Errorf("target %q: remote is only supported for rclone", t.ID)
			}
			if t.Mode == "" {
				t.Mode = "copy"
			}
			if t.Mode != "copy" && t.Mode != "sync" {
				return nil, fmt.Errorf("target %q: mode must be copy or sync", t.ID)
			}
			if t.Mode == "sync" && t.BackupDir == "" {
				return nil, fmt.Errorf("target %q: sync requires backup_dir", t.ID)
			}
			if t.BackupDir != "" && !cleanTargetPath(t.BackupDir) {
				return nil, fmt.Errorf("target %q: invalid backup_dir", t.ID)
			}
			if t.RemotePath != "" && !cleanTargetPath(t.RemotePath) {
				return nil, fmt.Errorf("target %q: invalid remote_path", t.ID)
			}
			if t.BackupDir != "" && pathsOverlap(t.BackupDir, t.RemotePath) {
				return nil, fmt.Errorf("target %q: backup_dir overlaps remote_path", t.ID)
			}
			if _, err := rclone.ValidateFlags(t.ExtraFlags); err != nil {
				return nil, fmt.Errorf("target %q: %w", t.ID, err)
			}
			if t.Type == "s3" {
				if t.Bucket == "" || strings.Contains(t.Bucket, "/") || strings.Contains(t.Bucket, "..") || strings.ContainsAny(t.Bucket, " \t\r\n") || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*[a-zA-Z0-9]$|^[a-zA-Z0-9]$`).MatchString(t.Bucket) {
					return nil, fmt.Errorf("target %q: invalid or missing bucket", t.ID)
				}
				if t.Endpoint != "" {
					if _, err := source.CleanURL(t.Endpoint); err != nil {
						return nil, fmt.Errorf("target %q: endpoint: %w", t.ID, err)
					}
				}
				if hasControlOrSpace(t.AccessKey) {
					return nil, fmt.Errorf("target %q: invalid access_key", t.ID)
				}
				if t.TokenEnv == "" {
					t.TokenEnv = "S3_SECRET_ACCESS_KEY"
				}
			} else if t.Type == "webdav" {
				if _, err := source.CleanURL(t.BaseURL); err != nil {
					return nil, fmt.Errorf("target %q: base_url: %w", t.ID, err)
				}
				if t.Username == "" || strings.ContainsFunc(t.Username, unicode.IsControl) {
					return nil, fmt.Errorf("target %q: username is required and must not contain controls", t.ID)
				}
				if t.TokenEnv == "" {
					t.TokenEnv = "WEBDAV_PASSWORD"
				}
			} else {
				if t.BaseURL != "" || t.Endpoint != "" || t.Bucket != "" || t.Region != "" || t.AccessKey != "" || t.Username != "" {
					return nil, fmt.Errorf("target %q: unexpected provider options", t.ID)
				}
				defaults := map[string]string{"gdrive": "GDRIVE_TOKEN", "onedrive": "ONEDRIVE_TOKEN", "dropbox": "DROPBOX_TOKEN", "aliyundrive": "ALIYUNDRIVE_TOKEN"}
				if t.TokenEnv == "" {
					t.TokenEnv = defaults[t.Type]
				}
			}
			if !validTokenEnv(t.TokenEnv) {
				return nil, fmt.Errorf("target %q: invalid token_env", t.ID)
			}
		default:
			return nil, fmt.Errorf("target %q: unsupported type", t.ID)
		}
	}
	return ids, nil
}

func cleanTargetPath(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, ":@\\?#") || strings.ContainsFunc(raw, unicode.IsControl) {
		return false
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	return true
}
func pathsOverlap(a, b string) bool {
	a, b = strings.ToLower(path.Clean("/"+a)), strings.ToLower(path.Clean("/"+b))
	if a == "/" || b == "/" {
		return true
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
func hasControlOrSpace(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func validTokenEnv(name string) bool {
	return envPattern.MatchString(name) && !strings.HasSuffix(name, "_FILE") && !strings.EqualFold(name, "API_TOKEN")
}

func requiredToken(kind, id, name string) (string, error) {
	token, err := readToken(name)
	if err == nil && token == "" {
		err = fmt.Errorf("%s %q requires %s or %s_FILE", kind, id, name, name)
	}
	return token, err
}

func readToken(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if file := os.Getenv(name + "_FILE"); file != "" {
		if value != "" {
			return "", fmt.Errorf("set only one of %s and %s_FILE", name, name)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("cannot read credential file specified by %s_FILE", name)
		}
		value = strings.TrimSpace(string(data))
		if value == "" {
			return "", fmt.Errorf("credential file specified by %s_FILE is empty", name)
		}
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("credential specified by %s contains invalid whitespace or control characters", name)
	}
	return value, nil
}

func (l Log) Logger(out io.Writer) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(l.Level)) // The configuration has already validated the level.
	options := &slog.HandlerOptions{Level: level}
	if l.Format == "json" {
		return slog.New(slog.NewJSONHandler(out, options))
	}
	return slog.New(slog.NewTextHandler(out, options))
}
