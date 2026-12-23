package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"github.com/Mankvis/octobackup/internal/config"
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
