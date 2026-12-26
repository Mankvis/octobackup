package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
)

func TestRemovedTaskDoesNotDeleteAccountManagedToken(t *testing.T) {
	dir := t.TempDir()
	if err := config.WriteManagedSecret(dir, "account", "acct", "account-token"); err != nil {
		t.Fatal(err)
	}
	cleanupRemovedSecrets(dir, map[string]bool{"task": true}, map[string]bool{}, map[string]bool{"acct": true}, map[string]bool{"acct": true})
	if !config.ManagedSecretExists(dir, "account", "acct") {
		t.Fatal("removing a backup task deleted its account token")
	}
	if err := config.WriteManagedSecret(dir, "source", "acct", "legacy-token"); err != nil {
		t.Fatal(err)
	}
	cleanupRemovedSecrets(dir, map[string]bool{"acct": true}, map[string]bool{}, map[string]bool{"acct": true}, map[string]bool{"acct": true})
	if !config.ManagedSecretExists(dir, "source", "acct") {
		t.Fatal("removed source token still belongs to configured account")
	}
	cleanupRemovedSecrets(dir, map[string]bool{}, map[string]bool{}, map[string]bool{"acct": true}, map[string]bool{})
	if config.ManagedSecretExists(dir, "account", "acct") || config.ManagedSecretExists(dir, "source", "acct") {
		t.Fatal("removed account did not clean both managed token paths")
	}
}

func TestDeleteReposPreservesFilesWithoutDeleteFiles(t *testing.T) {
	m, store, dataDir := deletionTestManager(t, map[string]state.Repository{
		"main:1": {SourceID: "main", LocalPath: "github.com/alice/project.git"},
	})
	local := filepath.Join(dataDir, "repos", "github.com", "alice", "project.git")
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := m.DeleteRepos(context.Background(), []string{"main:1"}, false)
	if err != nil || result.Deleted != 1 || result.DeletedFiles != 0 {
		t.Fatalf("delete result: %+v %v", result, err)
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("local repo was removed: %v", err)
	}
	snapshot, err := store.Snapshot()
	if err != nil || len(snapshot.Repos) != 0 {
		t.Fatalf("remaining records: %+v %v", snapshot.Repos, err)
	}
}

func TestDeleteReposRemovesUnsharedAndKeepsSharedFiles(t *testing.T) {
	localPath := "github.com/alice/shared.git"
	uniquePath := "github.com/alice/unique.git"
	m, _, dataDir := deletionTestManager(t, map[string]state.Repository{
		"main:1": {SourceID: "main", LocalPath: localPath},
		"old:1":  {SourceID: "old", LocalPath: localPath},
		"main:2": {SourceID: "main", LocalPath: uniquePath},
	})
	for _, relative := range []string{localPath, uniquePath} {
		path := filepath.Join(dataDir, "repos", filepath.FromSlash(relative))
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "HEAD"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		meta := filepath.Join(dataDir, "metadata", "github.com", "alice", strings.TrimSuffix(filepath.Base(path), ".git"))
		if err := os.MkdirAll(meta, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(meta, "repo.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := m.DeleteRepos(context.Background(), []string{"main:1", "main:2"}, true)
	if err != nil || result.Deleted != 2 || result.DeletedFiles != 1 || result.KeptSharedFiles != 1 {
		t.Fatalf("delete result: %+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "repos", filepath.FromSlash(localPath))); err != nil {
		t.Fatalf("shared repository removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "metadata", "github.com", "alice", "shared")); err != nil {
		t.Fatalf("shared metadata removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "repos", filepath.FromSlash(uniquePath))); !os.IsNotExist(err) {
		t.Fatalf("unique repository still exists: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "metadata", "github.com", "alice", "unique")); !os.IsNotExist(err) {
		t.Fatalf("unique metadata still exists: %v", err)
	}
}

func TestDeleteReposRejectsTraversalAndSymlinkPaths(t *testing.T) {
	outside := t.TempDir()
	marker := filepath.Join(outside, "keep-me")
	if err := os.WriteFile(marker, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "repos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dataDir, "repos", "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "archived"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dataDir, "archived", "escape")); err != nil {
		t.Fatal(err)
	}
	repos := map[string]state.Repository{
		"bad-local":    {SourceID: "main", LocalPath: "../outside.git"},
		"link-local":   {SourceID: "main", LocalPath: "escape/alice/repo.git"},
		"bad-archive":  {SourceID: "main", ArchivePath: "../../outside"},
		"link-archive": {SourceID: "main", ArchivePath: "escape/file.tar"},
	}
	m, _, _ := deletionTestManagerAt(t, dataDir, repos)
	result, err := m.DeleteRepos(context.Background(), []string{"bad-local", "link-local", "bad-archive", "link-archive"}, true)
	if err != nil || result.Deleted != len(repos) || result.DeletedFiles != 0 {
		t.Fatalf("delete unsafe records: %+v %v", result, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("outside marker was removed: %v", err)
	}
}

func TestDeleteReposConflictsWithActiveBackup(t *testing.T) {
	cfg := config.Config{Backup: config.Backup{DataDir: t.TempDir(), MaxConcurrency: 1}}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := backup.New(cfg, []source.Source{pausedManagerSource{}}, nil, store, logger)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		runner.Wait()
	}()
	runID, err := runner.Start(ctx, backup.Incremental)
	if err != nil {
		t.Fatal(err)
	}
	m := &runtimeManager{cfg: cfg, store: store, runner: runner}
	_, err = m.DeleteRepos(context.Background(), []string{"missing"}, false)
	var conflict *backup.ConflictError
	if !errors.As(err, &conflict) || conflict.RunID != runID || conflict.RetryAfter != 15 {
		t.Fatalf("active backup conflict: %#v", err)
	}
}

func deletionTestManager(t *testing.T, repos map[string]state.Repository) (*runtimeManager, *state.JSONStore, string) {
	t.Helper()
	return deletionTestManagerAt(t, t.TempDir(), repos)
}

func deletionTestManagerAt(t *testing.T, dataDir string, repos map[string]state.Repository) (*runtimeManager, *state.JSONStore, string) {
	t.Helper()
	cfg := config.Config{Backup: config.Backup{DataDir: dataDir, MaxConcurrency: 1}}
	store := state.NewJSONStore(dataDir)
	if err := store.Update(func(snapshot *state.Snapshot) {
		for key, repo := range repos {
			snapshot.Repos[key] = repo
		}
	}); err != nil {
		t.Fatal(err)
	}
	runner := backup.New(cfg, nil, nil, store, nil)
	return &runtimeManager{cfg: cfg, store: store, runner: runner}, store, dataDir
}

type pausedManagerSource struct{}

func (pausedManagerSource) ID() string                      { return "main" }
func (pausedManagerSource) Credentials() source.Credentials { return source.Credentials{} }
func (pausedManagerSource) List(ctx context.Context) ([]source.Repository, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCLIArguments(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &out, io.Discard); err != nil || out.String() != "octobackup v0.4.0\n" {
		t.Fatalf("version: %s %v", &out, err)
	}
	for _, args := range [][]string{nil, {"unknown"}, {"run"}, {"run", "--full"}, {"serve", "--full"}, {"version", "extra"}} {
		if err := run(context.Background(), args, io.Discard, io.Discard); err == nil {
			t.Fatalf("accepted invalid arguments %v", args)
		}
	}
}

func TestServeAndGracefulShutdown(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "unused-fixture")
	t.Setenv("GITHUB_TOKEN_FILE", "")
	t.Setenv("API_TOKEN", "")
	t.Setenv("API_TOKEN_FILE", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := fmt.Sprintf("sources: [{id: fixture, type: github}]\nschedule: {enabled: false}\nhttp: {bind_addr: %q}\n", addr)
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve", "--config", path}, io.Discard, io.Discard) }()
	client := &http.Client{Timeout: time.Second}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("health: %d", resp.StatusCode)
			}
			break
		}
		select {
		case <-ticker.C:
		case err := <-done:
			t.Fatalf("server exited early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestCLIPhaseTwoConfiguredForgejoToRclone(t *testing.T) {
	fixture := t.TempDir()
	upstream := filepath.Join(fixture, "upstream")
	bare := filepath.Join(upstream, "alice", "project.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0700); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := exec.Command(git, "init", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, raw)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + upstream, "GIT_HTTP_EXPORT_ALL=1"}, Stderr: io.Discard}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/repos":
			if r.Header.Get("Authorization") != "token fixture-pat" {
				t.Error("expected Forgejo REST authorization")
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 5, "name": "project", "owner": map[string]string{"login": "alice"}, "private": true,
				"clone_url": "http://" + r.Host + "/alice/project.git", "default_branch": "main"}})
		default:
			_, token, ok := r.BasicAuth()
			if !ok || token != "fixture-pat" {
				t.Error("expected Forgejo Git authorization")
			}
			backend.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	secret := filepath.Join(fixture, "secret")
	if err := os.WriteFile(secret, []byte("fixture-pat\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITEA_TOKEN", "")
	t.Setenv("GITEA_TOKEN_FILE", secret)
	t.Setenv("API_TOKEN", "")
	t.Setenv("API_TOKEN_FILE", "")
	bin := filepath.Join(fixture, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := filepath.Join(fixture, "rclone.args")
	t.Setenv("OCTOBACKUP_FIXTURE_ARGS", args)
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$OCTOBACKUP_FIXTURE_ARGS\"\ncat >/dev/null\n"), 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(fixture, "data")
	yaml := fmt.Sprintf(`sources:
  - id: forge
    type: forgejo
    base_url: %q
    targets: [cloud]
backup: {data_dir: %q, min_free_disk_mb: 0, request_interval: 0s}
targets:
  - {id: cloud, type: rclone, remote: 'remote:saved'}
`, srv.URL, data)
	cfg := filepath.Join(fixture, "config.yaml")
	if err := os.WriteFile(cfg, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := run(context.Background(), []string{"run", "--once", "--full", "--config", cfg}, io.Discard, &log); err != nil {
		t.Fatalf("run: %v\n%s", err, &log)
	}
	raw, err := os.ReadFile(args)
	if err != nil || !strings.HasPrefix(string(raw), "copy\n") || !strings.Contains(string(raw), "remote:saved") {
		t.Fatalf("rclone args: %s %v", raw, err)
	}
	snapshot, err := os.ReadFile(filepath.Join(data, "backup_state.json"))
	if err != nil || !bytes.Contains(snapshot, []byte(`"forge:5"`)) || !bytes.Contains(snapshot, []byte(`"cloud": 1`)) || bytes.Contains(snapshot, []byte("fixture-pat")) {
		t.Fatalf("state: %s %v", snapshot, err)
	}
}

func TestIsTempPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/tmp", true},
		{"/tmp/octobackup/data", true},
		{"/private/tmp/octobackup/data", true},
		{"/var/tmp/octobackup", true},
		{"/private/var/tmp/octobackup", true},
		{"/data", false},
		{"/opt/octobackup/data", false},
		{"/tmp-data/octobackup", false},
	}
	for _, tc := range cases {
		if got := isTempPath(tc.path); got != tc.want {
			t.Errorf("isTempPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
