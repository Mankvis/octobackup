package backup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/source"
	githubsource "github.com/Mankvis/octobackup/internal/source/github"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
)

const fixtureToken = "test-private-token"

func git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func testConfig(t *testing.T) config.Config {
	return config.Config{Backup: config.Backup{DataDir: t.TempDir(), MaxConcurrency: 1, RepoTimeout: 12 * time.Second, ForceRefreshEvery: time.Hour}}
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRealGitBackupLifecycle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	upstream := filepath.Join(root, "alice", "repo.git")
	if err := os.MkdirAll(filepath.Dir(upstream), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, "init", "--bare", "-b", "main", upstream)
	git(t, "init", "--bare", "-b", "main", filepath.Join(root, "alice", "empty.git"))
	work := t.TempDir()
	git(t, "init", "-b", "main", work)
	git(t, "-C", work, "config", "user.name", "Tester")
	git(t, "-C", work, "config", "user.email", "tester@example.test")
	git(t, "-C", work, "commit", "--allow-empty", "-m", "original")
	original := git(t, "-C", work, "rev-parse", "HEAD")
	git(t, "-C", work, "tag", "release")
	git(t, "-C", work, "branch", "retained")
	git(t, "-C", work, "push", upstream, "main", "retained", "release")
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, Stderr: io.Discard}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + fixtureToken))
	var repoRequests, successes, failures atomic.Int32
	var renamed, blackout atomic.Bool
	pushed := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/user/repos":
			if req.Header.Get("Authorization") != "Bearer "+fixtureToken {
				t.Error("missing API authorization")
				w.WriteHeader(401)
				return
			}
			name := "repo"
			if renamed.Load() {
				name = "renamed"
			}
			w.Header().Set("Content-Type", "application/json")
			repos := []map[string]any{}
			if !blackout.Load() {
				for i, name := range []string{name, "empty"} {
					repos = append(repos, map[string]any{"id": i + 1, "name": name, "owner": map[string]string{"login": "alice"}, "private": true, "size": 0, "default_branch": "main", "description": "secret " + fixtureToken, "pushed_at": pushed, "clone_url": "http://" + req.Host + "/alice/" + name + ".git"})
				}
			}
			_ = json.NewEncoder(w).Encode(repos)
		case "/success":
			successes.Add(1)
			w.WriteHeader(204)
		case "/failure":
			failures.Add(1)
			w.WriteHeader(204)
		default:
			scheme, value, _ := strings.Cut(req.Header.Get("Authorization"), " ")
			if !strings.EqualFold(scheme, "Basic") || value != encoded {
				t.Errorf("missing Git authorization for %s", req.URL.Path)
				w.WriteHeader(401)
				return
			}
			if !strings.Contains(req.URL.Path, "empty.git") {
				repoRequests.Add(1)
			}
			backend.ServeHTTP(w, req)
		}
	}))
	defer srv.Close()
	s, err := githubsource.New(githubsource.Options{ID: "main", Token: fixtureToken, BaseURL: srv.URL, IncludeForks: true, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.Backup.SkipUnchanged = true
	cfg.Heartbeat = config.Heartbeat{URL: srv.URL + "/success", FailureURL: srv.URL + "/failure"}
	data := cfg.Backup.DataDir
	store := state.NewJSONStore(data)
	runner := New(cfg, []source.Source{s}, gitcmd.New(), store, discardLog())
	stale := filepath.Join(data, "repos", "127.0.0.1", "alice", "stale.git.repair.tmp")
	if err := os.MkdirAll(stale, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(mode string) state.Snapshot {
		t.Helper()
		if err := runner.Run(ctx, mode); err != nil {
			t.Fatal(err)
		}
		snap, err := store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	snap := run(Incremental)
	dir := filepath.Join(data, "repos", "127.0.0.1", "alice", "repo.git")
	if snap.LastRun.Summary != (state.Summary{Total: 2, Updated: 1, Empty: 1}) {
		t.Fatalf("first run: %+v", snap.LastRun)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staging directory remains: %v", err)
	}
	if _, err := os.Stat(dir + ".tmp"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("atomic clone staging remains: %v", err)
	}
	if got := git(t, "-C", dir, "config", "--get-all", "remote.origin.fetch"); got != "+refs/heads/*:refs/heads/*\n+refs/tags/*:refs/tags/*" {
		t.Fatal(got)
	}
	if got := git(t, "-C", dir, "config", "--get", "gc.pruneExpire"); got != "never" {
		t.Fatal(got)
	}
	before := repoRequests.Load()
	snap = run(Incremental)
	if snap.LastRun.Summary.Skipped != 1 || repoRequests.Load() != before {
		t.Fatalf("skip: %+v", snap.LastRun)
	}
	git(t, "-C", work, "checkout", "--orphan", "replacement")
	git(t, "-C", work, "commit", "--allow-empty", "-m", "replacement")
	replacement := git(t, "-C", work, "rev-parse", "HEAD")
	git(t, "-C", work, "push", "--force", upstream, "HEAD:refs/heads/main", ":refs/heads/retained", ":refs/tags/release")
	// The remote changed with the same pushed_at. Expiry forces a real fetch.
	runner.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	snap = run(Incremental)
	if snap.LastRun.Summary.Updated != 1 || repoRequests.Load() <= before {
		t.Fatalf("refresh: %+v", snap.LastRun)
	}
	if got := git(t, "-C", dir, "rev-parse", "HEAD"); got != replacement {
		t.Fatal(got)
	}
	if got := git(t, "-C", dir, "rev-parse", "refs/heads/retained"); got != original {
		t.Fatal(got)
	}
	if got := git(t, "-C", dir, "rev-parse", "refs/tags/release"); got != original {
		t.Fatal(got)
	}
	git(t, "-C", dir, "cat-file", "-e", original+"^{commit}")
	newUpstream := filepath.Join(root, "alice", "renamed.git")
	if err := os.Rename(upstream, newUpstream); err != nil {
		t.Fatal(err)
	}
	renamed.Store(true)
	// A rename also bypasses skip even though pushed_at still matches.
	snap = run(Incremental)
	if record := snap.Repos["main:1"]; record.FullName != "alice/renamed" || record.LocalPath != "127.0.0.1/alice/repo.git" {
		t.Fatalf("rename: %+v", record)
	}
	if got := git(t, "-C", dir, "config", "--get", "remote.origin.url"); got != srv.URL+"/alice/renamed.git" {
		t.Fatal(got)
	}
	runner.cfg.PruneRefs = true
	before = repoRequests.Load()
	snap = run(Full)
	if snap.LastRun.Summary.Updated != 1 || repoRequests.Load() <= before {
		t.Fatalf("full: %+v", snap.LastRun)
	}
	if got := git(t, "-C", dir, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Fatal(got)
	}
	git(t, "-C", dir, "cat-file", "-e", original+"^{commit}")
	blackout.Store(true)
	if err := runner.Run(ctx, Incremental); err == nil || !strings.Contains(err.Error(), "circuit breaker") {
		t.Fatalf("empty discovery: %v", err)
	}
	if successes.Load() != 5 || failures.Load() != 1 {
		t.Fatalf("heartbeats: %d success, %d failure", successes.Load(), failures.Load())
	}
	if err := filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if bytes.Contains(raw, []byte(fixtureToken)) || bytes.Contains(raw, []byte(encoded)) {
			t.Errorf("credential written to %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

type testSource struct {
	list  func(context.Context) ([]source.Repository, error)
	creds source.Credentials
}

func (s testSource) ID() string                                            { return "main" }
func (s testSource) Credentials() source.Credentials                       { return s.creds }
func (s testSource) List(ctx context.Context) ([]source.Repository, error) { return s.list(ctx) }

type testGit struct {
	pull   func(context.Context, source.Repository) (bool, error)
	usable bool
}

func (g testGit) Usable(context.Context, string) bool { return g.usable }
func (g testGit) Pull(ctx context.Context, _ string, repo source.Repository, _ source.Credentials, _, _ bool) (bool, error) {
	return g.pull(ctx, repo)
}

func (g testGit) PullWiki(context.Context, string, source.Repository, source.Credentials, bool) (bool, error) {
	return false, nil
}
func (g testGit) FetchLFS(context.Context, string, string, source.Credentials) error { return nil }
func (g testGit) Verify(context.Context, string) error                               { return nil }

func fixtures(n int) []source.Repository {
	repos := make([]source.Repository, n)
	for i := range repos {
		name := fmt.Sprintf("repo-%d", i+1)
		repos[i] = source.Repository{ID: fmt.Sprint(i + 1), Host: "example.test", Owner: "alice", Name: name, FullName: "alice/" + name, CloneURL: "https://example.test/alice/" + name + ".git", PushedAt: time.Unix(1, 0)}
	}
	return repos
}

func TestCircuitBreakerAndDurableProgress(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status, calls int
		limited       bool
	}{
		{"three rate limits", 429, 3, true},
		{"authentication", 401, 1, false},
		{"three forbidden repositories", 403, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(t)
			store := state.NewJSONStore(cfg.Backup.DataDir)
			calls := 0
			s := testSource{list: func(context.Context) ([]source.Repository, error) { return fixtures(5), nil }}
			g := testGit{pull: func(context.Context, source.Repository) (bool, error) {
				snap, err := store.Snapshot()
				if err != nil || len(snap.Repos) != calls {
					t.Errorf("previous repository wasn't persisted: %d %+v %v", calls, snap, err)
				}
				calls++
				return false, &source.HTTPError{Operation: "fixture", Status: tc.status, RateLimited: tc.limited}
			}}
			r := New(cfg, []source.Source{s}, g, store, discardLog())
			if err := r.Run(context.Background(), Incremental); err == nil || !strings.Contains(err.Error(), "circuit breaker") {
				t.Fatalf("run error: %v", err)
			}
			snap, err := store.Snapshot()
			if err != nil || calls != tc.calls || snap.LastRun.Summary.Failed != tc.calls || snap.LastRun.Summary.Total != 5 || len(snap.Repos) != tc.calls {
				t.Fatalf("completed=%d state=%+v err=%v", calls, snap, err)
			}
		})
	}
}

func TestForbiddenRepositoryDoesNotAbortHealthyBackupsOrDistribution(t *testing.T) {
	cfg := testConfig(t)
	cfg.Sources = []config.Source{{ID: "main", Targets: []string{"offsite"}}}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	s := testSource{list: func(context.Context) ([]source.Repository, error) { return fixtures(3), nil }}
	calls, targetCalls := 0, 0
	g := testGit{pull: func(context.Context, source.Repository) (bool, error) {
		calls++
		if calls == 2 {
			return false, &source.HTTPError{Operation: "fixture", Status: 403}
		}
		return false, nil
	}}
	dest := targetFunc{id: "offsite", sync: func(_ context.Context, batch target.Batch) (int, error) {
		targetCalls++
		if len(batch.Repositories) != 2 {
			t.Errorf("target received %d repositories, want 2", len(batch.Repositories))
		}
		return len(batch.Repositories), nil
	}}
	r := New(cfg, []source.Source{s}, g, store, discardLog(), dest)
	if err := r.Run(context.Background(), Incremental); err == nil {
		t.Fatal("expected a partial failure")
	}
	snap, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || targetCalls != 1 {
		t.Fatalf("processed %d repositories and called target %d times", calls, targetCalls)
	}
	if got := snap.LastRun; got.Status != "partial_success" || got.Summary != (state.Summary{Total: 3, Updated: 2, Failed: 1}) {
		t.Fatalf("run result: %+v", got)
	}
	if snap.TargetStates["offsite"].LastStatus != "success" || snap.TargetStates["offsite"].LastSyncedCount != 2 {
		t.Fatalf("target state: %+v", snap.TargetStates["offsite"])
	}
}

func TestEmptySourceRunIsSkipped(t *testing.T) {
	cfg := testConfig(t)
	store := state.NewJSONStore(cfg.Backup.DataDir)
	r := New(cfg, nil, testGit{}, store, discardLog())
	if err := r.Run(context.Background(), Incremental); err != nil {
		t.Fatalf("empty-source run returned an error: %v", err)
	}
	snap, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastRun == nil || snap.LastRun.Status != "skipped" || snap.LastRun.Error != "" {
		t.Fatalf("empty-source run: %+v", snap.LastRun)
	}
}

func TestCrossProcessLockAndCancellation(t *testing.T) {
	cfg := testConfig(t)
	store := state.NewJSONStore(cfg.Backup.DataDir)
	started := make(chan struct{})
	s := testSource{list: func(ctx context.Context) ([]source.Repository, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	r := New(cfg, []source.Source{s}, testGit{}, store, discardLog())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	id, err := r.Start(ctx, Incremental)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("run never started")
	}
	if _, err := r.Start(ctx, Full); err == nil {
		t.Fatal("in-process lock accepted a second run")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestLockSubprocess$")
	cmd.Env = append(os.Environ(), "OCTOBACKUP_TEST_LOCK_DIR="+cfg.Backup.DataDir, "OCTOBACKUP_TEST_LOCK_RUN="+id)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("subprocess: %v %s", err, out)
	}
	cancel()
	r.Wait()
	snap, err := store.Snapshot()
	if err != nil || snap.LastRun.Status != "cancelled" || r.Active() != nil {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	lock, err := acquireLock(cfg.Backup.DataDir, ActiveRun{ID: "new"})
	if err != nil {
		t.Fatal(err)
	}
	releaseLock(lock)
}

func TestLockSubprocess(t *testing.T) {
	data, ok := os.LookupEnv("OCTOBACKUP_TEST_LOCK_DIR")
	if !ok {
		t.Skip("subprocess fixture")
	}
	lock, err := acquireLock(data, ActiveRun{ID: "child"})
	if lock != nil {
		releaseLock(lock)
		t.Fatal("child acquired parent lock")
	}
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.RunID != os.Getenv("OCTOBACKUP_TEST_LOCK_RUN") || conflict.RetryAfter <= 0 {
		t.Fatalf("unexpected conflict: %#v %v", conflict, err)
	}
}

func TestConcurrentWorkAndDiskPrecheck(t *testing.T) {
	cfg := testConfig(t)
	cfg.Backup.MaxConcurrency = 2
	cfg.Backup.MinFreeDiskMB = 1
	store := state.NewJSONStore(cfg.Backup.DataDir)
	var listed atomic.Int32
	s := testSource{list: func(context.Context) ([]source.Repository, error) { listed.Add(1); return fixtures(4), nil }}
	ready := make(chan string, 4)
	release := make(chan struct{})
	var guard sync.Once
	unblock := func() { guard.Do(func() { close(release) }) }
	defer unblock()
	g := testGit{pull: func(ctx context.Context, repo source.Repository) (bool, error) {
		ready <- repo.ID
		select {
		case <-release:
			return false, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}}
	r := New(cfg, []source.Source{s}, g, store, discardLog())
	r.freeDisk = func(string) (uint64, error) { return 0, nil }
	if err := r.Run(context.Background(), Full); err == nil || !strings.Contains(err.Error(), "disk space") || listed.Load() != 0 {
		t.Fatalf("disk precheck: %v", err)
	}
	r.freeDisk = func(string) (uint64, error) { return 1024, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := r.Start(ctx, Full); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("two workers did not start")
		}
	}
	select {
	case <-ready:
		t.Fatal("exceeded worker limit")
	case <-time.After(30 * time.Millisecond):
	}
	unblock()
	r.Wait()
	snap, err := store.Snapshot()
	if err != nil || snap.LastRun.Summary.Updated != 4 {
		t.Fatalf("parallel run: %+v %v", snap, err)
	}
}

func TestRateLimitStreakNotResetByOtherErrorsAndCancelDoesNotPolluteState(t *testing.T) {
	// I-1: non-rate-limit failure between rate-limit failures must not reset the breaker streak.
	t.Run("non-rate-limit error preserves streak", func(t *testing.T) {
		cfg := testConfig(t)
		store := state.NewJSONStore(cfg.Backup.DataDir)
		s := testSource{list: func(context.Context) ([]source.Repository, error) { return fixtures(5), nil }}
		errs := []error{
			&source.HTTPError{Operation: "fixture", Status: 429, RateLimited: true},
			errors.New("transient git error"),
			&source.HTTPError{Operation: "fixture", Status: 429, RateLimited: true},
			&source.HTTPError{Operation: "fixture", Status: 429, RateLimited: true},
		}
		calls := 0
		g := testGit{pull: func(context.Context, source.Repository) (bool, error) {
			err := errs[calls]
			calls++
			return false, err
		}}
		r := New(cfg, []source.Source{s}, g, store, discardLog())
		if err := r.Run(context.Background(), Incremental); err == nil || !strings.Contains(err.Error(), "rate-limit circuit breaker") {
			t.Fatalf("expected rate-limit breaker, got: %v", err)
		}
		if calls != 4 {
			t.Fatalf("expected breaker to trip after 3 rate limits (4 total calls), got %d", calls)
		}
	})

	// I-3: circuit breaker cancelling an in-flight worker must not mark that repo failed or bump ConsecutiveFailures.
	t.Run("cancelled inflight repo does not pollute state", func(t *testing.T) {
		cfg := testConfig(t)
		cfg.Backup.MaxConcurrency = 2
		store := state.NewJSONStore(cfg.Backup.DataDir)
		if err := store.Update(func(s *state.Snapshot) {
			s.Repos["main:2"] = state.Repository{
				SourceID: "main", RepoID: "2", Host: "example.test", FullName: "alice/repo-2",
				LocalPath: "example.test/alice/repo-2.git", Status: "updated", ConsecutiveFailures: 0,
			}
		}); err != nil {
			t.Fatal(err)
		}
		s := testSource{list: func(context.Context) ([]source.Repository, error) { return fixtures(2), nil }}
		repo2Started := make(chan struct{})
		g := testGit{pull: func(ctx context.Context, repo source.Repository) (bool, error) {
			if repo.ID == "2" {
				close(repo2Started)
				<-ctx.Done()
				return false, ctx.Err()
			}
			<-repo2Started
			return false, &source.HTTPError{Operation: "fixture", Status: 401}
		}}
		r := New(cfg, []source.Source{s}, g, store, discardLog())
		if err := r.Run(context.Background(), Incremental); err == nil || !strings.Contains(err.Error(), "authentication circuit breaker") {
			t.Fatalf("expected auth circuit breaker, got: %v", err)
		}
		snap, err := store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		repo2 := snap.Repos["main:2"]
		if repo2.Status != "updated" || repo2.ConsecutiveFailures != 0 || repo2.LastError != "" {
			t.Fatalf("in-flight cancelled repo state was polluted: %+v", repo2)
		}
		if snap.LastRun.Summary.Failed != 1 {
			t.Fatalf("expected only 1 failed repo (not cancelled in-flight repo), got %+v", snap.LastRun.Summary)
		}
	})
}
