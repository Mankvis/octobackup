package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedSecretsAndSaveAtomic(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("API_TOKEN", "")
	t.Setenv("API_TOKEN_FILE", "")

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfgPath := filepath.Join(dir, "config.yaml")

	if err := WriteManagedSecret(dataDir, "source", "gh-main", "managed-gh-secret"); err != nil {
		t.Fatal(err)
	}
	secretPath, err := ManagedSecretPath(dataDir, "source", "gh-main")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(secretPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("secret file perms: %v %v", info, err)
	}

	raw := `sources:
  - id: gh-main
    type: github
backup:
  data_dir: ` + dataDir + `
`
	cfg, err := Decode(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sources[0].Token != "managed-gh-secret" || cfg.Sources[0].TokenSource != "managed" {
		t.Fatalf("expected managed token, got source=%q", cfg.Sources[0].TokenSource)
	}

	// SaveAtomic must not leak tokens into YAML and must round-trip cleanly.
	if !IsWritable(cfgPath) {
		t.Fatal("expected temp config path to be writable")
	}
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "managed-gh-secret") {
		t.Fatalf("token leaked into config.yaml: %s", saved)
	}
	reloaded, err := Load(cfgPath)
	if err != nil || reloaded.Sources[0].Token != "managed-gh-secret" {
		t.Fatalf("reload failed: %v", err)
	}
}

func TestTargetSecretsCleanupAndValidation(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")

	// OAuth JSON gets compacted and stored with 0600 permissions.
	oauthTarget := Target{ID: "my-gdrive", Type: "gdrive"}
	if err := WriteTargetSecret(dataDir, oauthTarget, "{\n  \"access_token\": \"a1\",\n  \"refresh_token\": \"r1\"\n}"); err != nil {
		t.Fatal(err)
	}
	if err := WriteManagedClientSecret(dataDir, "my-gdrive", "custom-client-secret"); err != nil {
		t.Fatal(err)
	}
	val, src, err := ReadTargetSecret(dataDir, &oauthTarget)
	if err != nil || src != "managed" || val != `{"access_token":"a1","refresh_token":"r1"}` {
		t.Fatalf("unexpected oauth secret: (%q, %q, %v)", val, src, err)
	}
	cs, csSrc, err := ReadClientSecret(dataDir, "my-gdrive", "gdrive", "")
	if err != nil || csSrc != "managed" || cs != "custom-client-secret" {
		t.Fatalf("unexpected client secret: (%q, %q, %v)", cs, csSrc, err)
	}

	// WebDAV allows spaces in password, rejects newlines.
	davTarget := Target{ID: "my-nas", Type: "webdav"}
	if err := WriteTargetSecret(dataDir, davTarget, "pass with spaces"); err != nil {
		t.Fatal(err)
	}
	if err := WriteTargetSecret(dataDir, davTarget, "bad\npass"); err == nil {
		t.Fatal("expected newline in webdav password to be rejected")
	}

	// DeleteManagedSecret removes both token and client_secret idempotently.
	if err := DeleteManagedSecret(dataDir, "target", "my-gdrive"); err != nil {
		t.Fatal(err)
	}
	if ManagedSecretExists(dataDir, "target", "my-gdrive") || ManagedClientSecretExists(dataDir, "my-gdrive") {
		t.Fatal("expected target secret files to be deleted")
	}
	if err := DeleteManagedSecret(dataDir, "target", "my-gdrive"); err != nil {
		t.Fatalf("expected idempotent delete, got %v", err)
	}

	// Target.Name is allowed on all target types including rclone and gitea.
	raw := `sources:
  - id: gh
    type: github
targets:
  - id: rc
    name: My Cloud
    type: rclone
    remote: remote:backups
  - id: gt
    name: Home Gitea
    type: gitea
    base_url: https://git.example.com
backup:
  data_dir: ` + dataDir + `
`
	if err := WriteManagedSecret(dataDir, "source", "gh", "gh-tok"); err != nil {
		t.Fatal(err)
	}
	if err := WriteManagedSecret(dataDir, "target", "gt", "gt-tok"); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(strings.NewReader(raw)); err != nil {
		t.Fatalf("expected named rclone/gitea targets to validate: %v", err)
	}

	// Reject API_TOKEN as token_env and root overlap in managed sync mode.
	badEnv := `sources:
  - id: gh
    type: github
    token_env: API_TOKEN
`
	if _, err := Decode(strings.NewReader(badEnv)); err == nil {
		t.Fatal("expected API_TOKEN token_env to be rejected")
	}
	badSync := `sources:
  - id: gh
    type: github
targets:
  - id: s3t
    type: s3
    bucket: bkt
    mode: sync
    backup_dir: /archives
`
	if _, err := Decode(strings.NewReader(badSync)); err == nil {
		t.Fatal("expected empty remote_path (root) overlapping backup_dir in sync mode to be rejected")
	}
}
