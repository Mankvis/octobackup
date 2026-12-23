package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const minimal = `sources:
  - id: gh
    type: github
`

func TestDefaultsAndExample(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "fixture-token")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("API_TOKEN", "")
	t.Setenv("API_TOKEN_FILE", "")
	for _, load := range []func() (Config, error){
		func() (Config, error) { return Decode(strings.NewReader(minimal)) },
		func() (Config, error) { return Load("../../docs/config.example.yaml") },
	} {
		cfg, err := load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Sources[0].Token != "fixture-token" || cfg.Sources[0].Affiliation != "owner" || !*cfg.Sources[0].IncludeForks || !*cfg.Sources[0].IncludeArchived || !cfg.Backup.SkipUnchanged || cfg.Backup.ForceRefreshEvery != 168*time.Hour || cfg.Backup.RequestInterval != 2*time.Second || cfg.Backup.MaxConcurrency != 1 || !cfg.Schedule.RunOnStartup || cfg.HTTP.BindAddr != "0.0.0.0:8080" {
			t.Fatal("configuration defaults differ from the spec")
		}
	}
}

func TestMinimalStarterConfigLoadsWithoutSourceTokens(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("GITEA_TOKEN", "")
	t.Setenv("API_TOKEN", "starter-api-token")
	cfg, err := Load("../../docs/config.minimal.yaml")
	if err != nil {
		t.Fatalf("config.minimal.yaml failed to load without source tokens: %v", err)
	}
	if len(cfg.Accounts) != 0 || len(cfg.Sources) != 0 || len(cfg.Targets) != 0 || cfg.HTTP.BindAddr != "0.0.0.0:8080" {
		t.Fatalf("unexpected starter config: accounts=%d sources=%d targets=%d bind=%q", len(cfg.Accounts), len(cfg.Sources), len(cfg.Targets), cfg.HTTP.BindAddr)
	}
}

func TestSecretFilesAndCredentialConflicts(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "  ")
	t.Setenv("API_TOKEN", "")
	for env, value := range map[string]string{"GITHUB_TOKEN": "gh-secret", "API_TOKEN": "api-secret"} {
		file := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(file, []byte(" \n"+value+"\r\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(env+"_FILE", file)
	}
	cfg, err := Decode(strings.NewReader(minimal))
	if err != nil || cfg.Sources[0].Token != "gh-secret" || cfg.HTTP.Token != "api-secret" {
		t.Fatalf("secrets loading failed: %v", err)
	}
	t.Setenv("API_TOKEN", "duplicate-secret")
	if _, err := Decode(strings.NewReader(minimal)); err == nil || !strings.Contains(err.Error(), "set only one") || strings.Contains(err.Error(), "duplicate-secret") {
		t.Fatalf("bad conflict error: %v", err)
	}
}

func TestValidation(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"orgs", minimal + "    orgs: ['../example']\n", "invalid orgs"},
		{"targets", minimal + "targets: [{id: destination, type: rclone}]\n", "rclone remote"},
		{"source targets", minimal + "    targets: [destination]\n", "targets must reference"},
		{"token", minimal + "    token: DO_NOT_ECHO\n", "environment variables"},
		{"http token", minimal + "http: {token: DO_NOT_ECHO}\n", "environment variables"},
		{"bad type", strings.Replace(minimal, "github", "other", 1), "type must be"},
		{"orphan mode", minimal + "backup: {orphan_repos: delete}\n", "orphan_repos"},
		{"cron", minimal + "schedule: {cron: '* * * * * *'}\n", "five-field"},
		{"timezone only", minimal + "schedule: {cron: 'TZ=UTC'}\n", "five-field"},
		{"concurrency", minimal + "backup: {max_concurrency: 6}\n", "max_concurrency"},
		{"timeout", minimal + "backup: {repo_timeout: '0s'}\n", "timeout"},
		{"interval", minimal + "backup: {request_interval: '-1s'}\n", "request_interval"},
		{"disk space", minimal + "backup: {min_free_disk_mb: -1}\n", "min_free_disk_mb"},
		{"multi document", minimal + "---\n{}\n", "exactly one"},
		{"unknown", minimal + "scheduel: {}\n", "invalid configuration"},
		{"affiliation", minimal + "    affiliation: owner,wrong\n", "affiliation"},
		{"heartbeat", minimal + "heartbeat: {failure_url: 'http://DO_NOT_ECHO@example.test/'}\n", "heartbeat.failure_url"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := Decode(strings.NewReader(test.text))
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "DO_NOT_ECHO") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestPhaseTwoConfiguration(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "github-fixture")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("GITEA_TOKEN", "")
	secret := filepath.Join(t.TempDir(), "forgejo-token")
	if err := os.WriteFile(secret, []byte("forgejo-fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITEA_TOKEN_FILE", secret)
	text := `sources:
  - id: github
    type: github
    orgs: [engineering]
    include: ['engineering/*', 'personal-*']
    exclude: ['*-draft']
    include_wikis: true
    include_gists: true
    include_starred: true
    include_lfs: true
    targets: [cold, forge]
  - id: forgejo
    type: forgejo
    base_url: https://git.example.com/subpath
    exclude_orgs: [backup-github]
    targets: [cold]
backup: {orphan_repos: archive}
targets:
  - {id: cold, type: rclone, remote: 'storage:bucket/repos'}
  - {id: forge, type: gitea, base_url: 'https://git.example.com/subpath', target_owner: backup-github}
notifications:
  webhook: {enabled: true, url: https://notify.example.com/hook}
`
	cfg, err := Decode(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sources[1].Token != "forgejo-fixture" || cfg.Targets[1].Token != cfg.Sources[1].Token || cfg.Targets[1].Visibility != "source" || cfg.Targets[0].Mode != "copy" || cfg.Targets[0].Timeout != cfg.Backup.RepoTimeout || !cfg.Backup.VerifyOnFull || cfg.Backup.RepairAfterFailures != 3 || !cfg.Notifications.Webhook.OnFailureOnly {
		t.Fatal("unexpected Phase 2 defaults or token resolution")
	}
	cfg, err = Decode(strings.NewReader(strings.NewReplacer("orphan_repos: archive", "orphan_repos: archive, verify_on_full: false, repair_after_failures: 0", "enabled: true, url:", "enabled: true, on_failure_only: false, url:").Replace(text)))
	if err != nil || cfg.Notifications.Webhook.OnFailureOnly || cfg.Backup.RepairAfterFailures != 0 || cfg.Backup.VerifyOnFull {
		t.Fatalf("overrides: %v", err)
	}
	for _, tc := range []struct{ old, replacement, want string }{
		{"'*-draft'", "'[invalid'", "glob"},
		{"[cold, forge]", "[cold, cold]", "unique"},
		{"{id: forge, type: gitea", "{id: cold, type: gitea", "unique"},
		{"type: rclone", "type: rclone, mode: sync", "requires backup_dir"},
		{"type: rclone", "type: rclone, extra_flags: ['--backup-dir=DO_NOT_ECHO']", "unsafe"},
		{"type: rclone", "type: rclone, mode: sync, backup_dir: 'storage:bucket/repos/archive'", "overlap"},
		{"https://git.example.com/subpath", "https://user:DO_NOT_ECHO@git.example.com", "base_url"},
		{"backup-github}", "../backup-github}", "target_owner"},
		{"orphan_repos: archive", "repair_after_failures: -1", "repair_after_failures"},
		{"enabled: true, url: https://notify.example.com/hook", "enabled: true", "url is required"},
	} {
		_, err := Decode(strings.NewReader(strings.Replace(text, tc.old, tc.replacement, 1)))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "DO_NOT_ECHO") {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
}

func TestDecoupledAccountsAndLegacySources(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "account-token")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	text := `accounts:
  - {id: idle, type: github}
  - {id: shared, name: Shared, type: github}
sources:
  - {id: one, account_id: shared}
  - {id: two, account_id: shared}
`
	cfg, err := Decode(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Accounts) != 2 || len(cfg.Sources) != 2 || cfg.Sources[0].Token != "account-token" || cfg.Sources[1].Token != "account-token" {
		t.Fatalf("unexpected account config: %+v", cfg)
	}
	err = ValidateStruct(&Config{Accounts: []Account{}, Sources: []Source{{ID: "task", AccountID: "shared", Type: "github"}}})
	if err == nil || !strings.Contains(err.Error(), `source "task": account_id "shared" does not reference a configured account`) {
		t.Fatalf("account deletion should fail: %v", err)
	}
	legacy := "sources:\n  - id: old\n    type: github\n"
	if _, err := Decode(strings.NewReader(legacy)); err != nil {
		t.Fatalf("legacy inline source rejected: %v", err)
	}
}

func TestAccountReadsLegacySourceManagedSecret(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("API_TOKEN", "")
	t.Setenv("API_TOKEN_FILE", "")
	dir := t.TempDir()
	if err := WriteManagedSecret(dir, "source", "acct", "old-managed-token"); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Accounts: []Account{{ID: "acct", Type: "github"}}, Sources: []Source{{ID: "task", AccountID: "acct"}}, Backup: Backup{DataDir: dir, MaxConcurrency: 1, RepoTimeout: time.Minute, ForceRefreshEvery: time.Hour, OrphanRepos: "keep"}, Schedule: Schedule{Cron: "0 3 * * *"}, HTTP: HTTP{BindAddr: "127.0.0.1:8080"}, Log: Log{Level: "info", Format: "text"}}
	if err := ValidateAndResolve(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Accounts[0].Token != "old-managed-token" || cfg.Accounts[0].TokenSource != "managed" || cfg.Sources[0].Token != cfg.Accounts[0].Token {
		t.Fatalf("legacy managed token not migrated: %+v", cfg)
	}
}
