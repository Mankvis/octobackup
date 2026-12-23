package gitcmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
)

func TestGitRetryAndCleanup(t *testing.T) {
	for _, test := range []struct {
		status, attempts int
		limited          bool
	}{
		{401, 1, false}, {403, 1, false}, {429, 4, true}, {503, 4, false},
	} {
		t.Run(fmt.Sprint(test.status), func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					attempts.Add(1)
				}
				w.WriteHeader(test.status)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			c := New()
			c.retryBase = time.Millisecond
			dest := filepath.Join(t.TempDir(), "repo.git")
			_, err := c.Pull(ctx, dest, source.Repository{CloneURL: srv.URL + "/repo.git"}, source.Credentials{Username: "user", Token: "fixture"}, false, false)
			if err == nil {
				t.Fatal("expected clone to fail")
			}
			var httpErr *source.HTTPError
			if test.status < 500 && (!errors.As(err, &httpErr) || httpErr.Status != test.status || httpErr.RateLimited != test.limited) {
				t.Fatalf("classified as %T %v", err, err)
			}
			if attempts.Load() != int32(test.attempts) {
				t.Fatalf("attempts %d, want %d", attempts.Load(), test.attempts)
			}
			for _, path := range []string{dest, dest + ".tmp"} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("clone left %s: %v", path, err)
				}
			}
		})
	}
}

func TestForbiddenHTTPErrorUsesSafeDiagnosticAllowlist(t *testing.T) {
	const token = "raw-private-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	remote, err := source.CleanURL(srv.URL + "/alice/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	c := New()
	auth := newAuth(remote, source.Credentials{Username: "alice", Token: token})
	for _, tc := range []struct {
		stderr string
		want   string
	}{
		{"repository access blocked by DMCA: " + token, "repository access blocked or disabled on remote"},
		{"organization SAML SSO authorization required: " + token, "organization SAML SSO authorization required for token"},
		{"resource not accessible by integration: " + token, "token lacks access permission to this repository"},
		{"private diagnostic payload: " + token, "check token permissions and account access"},
	} {
		err := c.withRetry(context.Background(), auth, func() error {
			return &commandError{text: "git command failed: " + tc.stderr, status: http.StatusForbidden}
		})
		var httpErr *source.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Status != http.StatusForbidden {
			t.Fatalf("expected forbidden HTTPError, got %T %v", err, err)
		}
		if tc.want == "check token permissions and account access" {
			if httpErr.Detail != "" {
				t.Fatalf("unexpected allowlist detail: %q", httpErr.Detail)
			}
		} else if httpErr.Detail != tc.want {
			t.Fatalf("detail %q, want %q", httpErr.Detail, tc.want)
		}
		if strings.Contains(httpErr.Error(), token) || strings.Contains(httpErr.Error(), tc.stderr) {
			t.Fatalf("unsafe error leaked stderr: %q", httpErr.Error())
		}
	}
}

func TestRetryAfterAndCancellation(t *testing.T) {
	seen := make(chan struct{}, 1)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			attempts.Add(1)
		} else {
			seen <- struct{}{}
		}
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(403)
	}))
	defer srv.Close()
	c := New()
	c.retryBase = time.Millisecond
	dir := filepath.Join(t.TempDir(), "repo.git")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.Pull(ctx, dir, source.Repository{CloneURL: srv.URL + "/repo.git"}, source.Credentials{}, false, false)
		done <- err
	}()
	select {
	case <-seen:
	case <-time.After(3 * time.Second):
		t.Fatal("missing request for rate headers")
	}
	select {
	case err := <-done:
		t.Fatalf("stopped without honoring retry delay: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if attempts.Load() != 1 {
		t.Fatalf("retried before Retry-After: %d", attempts.Load())
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published incomplete clone", err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not interrupt backoff")
	}
	if _, err := os.Stat(dir + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary directory survived cancellation", err)
	}
}

func TestTraceIsolationAndStderrRedaction(t *testing.T) {
	const token = "fixture-unredacted-token"
	encoded := base64.StdEncoding.EncodeToString([]byte("test:" + token))
	for _, trace := range []string{"GIT_TRACE", "GIT_TRACE_PACKET", "GIT_TRACE_CURL", "GIT_CURL_VERBOSE", "GIT_TRACE2_EVENT"} {
		t.Setenv(trace, "1")
	}
	t.Setenv("GIT_CONFIG_PARAMETERS", "inherited-config")
	t.Setenv("OCTOBACKUP_CUSTOM_TOKEN", token)
	path := filepath.Join(t.TempDir(), "git-wrapper")
	script := `#!/bin/sh
if [ -n "$GIT_TRACE$GIT_TRACE_PACKET$GIT_TRACE_CURL$GIT_CURL_VERBOSE$GIT_TRACE2_EVENT$GIT_CONFIG_PARAMETERS$OCTOBACKUP_CUSTOM_TOKEN" ]; then
  echo 'inherited unsafe environment' >&2
fi
if [ "$GIT_CONFIG_COUNT" != '1' ] || [ "$GIT_CONFIG_KEY_0" != 'http.https://github.com/.extraHeader' ] || [ "$GIT_TERMINAL_PROMPT" != '0' ]; then
  echo 'invalid authentication setup' >&2
fi
printf '%s\n' "failed: ` + token + ` $GIT_CONFIG_VALUE_0" >&2
exit 1
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := New()
	c.binary = path
	_, err := c.Pull(context.Background(), filepath.Join(t.TempDir(), "repo.git"), source.Repository{CloneURL: "https://github.com/user/repo.git"}, source.Credentials{Username: "test", Token: token}, false, false)
	if err == nil {
		t.Fatal("expected command failure")
	}
	output := err.Error()
	if strings.Contains(output, token) || strings.Contains(output, encoded) || strings.Contains(output, "inherited unsafe environment") || strings.Contains(output, "invalid authentication setup") || strings.Count(output, "[REDACTED]") != 2 {
		t.Fatal(output)
	}
}

func TestLFSUsesBasicConfigAndBlocksCrashLogs(t *testing.T) {
	data := t.TempDir()
	dir, stub := filepath.Join(data, "repo.git"), filepath.Join(data, "git-stub")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_TRACE_CURL", "1")
	t.Setenv("LFS_DEBUG_HTTP", "1")
	t.Setenv("LFS_TEST_TOKEN", "private-lfs-token")
	code := `#!/bin/sh
case "$*" in
*'rev-parse --is-bare-repository') printf 'true\n'; exit 0;;
esac
[ "$GIT_CONFIG_COUNT" = 1 ] &&
[ "$GIT_CONFIG_KEY_0" = 'http.https://example.test/.extraHeader' ] &&
[ "$GIT_CONFIG_VALUE_0" = 'Authorization: Basic ` + base64.StdEncoding.EncodeToString([]byte("git-user:private-lfs-token")) + `' ] &&
[ -z "$GIT_TRACE_CURL$LFS_DEBUG_HTTP$LFS_TEST_TOKEN" ] || exit 11
case "$*" in
*'-c lfs.url=https://example.test/alice/project.git/info/lfs lfs fetch --all') ;;
*) exit 12;;
esac
path='` + filepath.Join(dir, "lfs", "logs") + `'
[ -f "$path" ] && [ ! -s "$path" ] || exit 13
if (echo "$GIT_CONFIG_VALUE_0" > "$path/crash.log") 2>/dev/null; then exit 14; fi
printf 'LFS matched\n' > '` + filepath.Join(data, "matched") + `'
echo "$GIT_CONFIG_VALUE_0 private-lfs-token https://example.test/signed?sig=EXTRA_SECRET" >&2
exit 7
`
	if err := os.WriteFile(stub, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	c := NewWithBinary(stub)
	err := c.FetchLFS(context.Background(), dir, "https://example.test/alice/project.git", source.Credentials{Username: "git-user", Token: "private-lfs-token"})
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "Basic") || strings.Contains(err.Error(), "EXTRA_SECRET") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "matched")); err != nil {
		t.Fatal("LFS command did not receive expected arguments and environment", err)
	}
	info, err := os.Stat(filepath.Join(dir, "lfs", "logs"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("bad crash log barrier: %v", err)
	}
}
