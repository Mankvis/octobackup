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
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/atomicfile"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/logbuf"
	"github.com/Mankvis/octobackup/internal/source"
	forgesource "github.com/Mankvis/octobackup/internal/source/gitea"
	githubsource "github.com/Mankvis/octobackup/internal/source/github"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
	forgetarget "github.com/Mankvis/octobackup/internal/target/gitea"
	"github.com/Mankvis/octobackup/internal/version"
)

type targetFunc struct {
	id   string
	sync func(context.Context, target.Batch) (int, error)
}

func (f targetFunc) ID() string { return f.id }
func (f targetFunc) Sync(ctx context.Context, batch target.Batch) (int, error) {
	return f.sync(ctx, batch)
}

type inventorySource struct {
	id        string
	inventory func() (source.Inventory, error)
}

func (s inventorySource) ID() string                                          { return s.id }
func (s inventorySource) Credentials() source.Credentials                     { return source.Credentials{} }
func (s inventorySource) Inventory(context.Context) (source.Inventory, error) { return s.inventory() }
func (s inventorySource) List(ctx context.Context) ([]source.Repository, error) {
	inv, err := s.Inventory(ctx)
	return inv.Selected, err
}

func TestBackupProgressLogsAreStructuredAndRedacted(t *testing.T) {
	cfg := testConfig(t)
	cfg.Sources = []config.Source{{ID: "main", Token: fixtureToken, Targets: []string{"offsite"}}}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	buf := logbuf.NewBuffer(100, logbuf.NewRedactor(cfg))
	logger := slog.New(logbuf.NewRingHandler(slog.NewTextHandler(io.Discard, nil), buf))
	repos := fixtures(2)
	repos[1].FullName = "alice/" + fixtureToken
	src := testSource{
		creds: source.Credentials{Token: fixtureToken},
		list:  func(context.Context) ([]source.Repository, error) { return repos, nil },
	}
	g := testGit{pull: func(_ context.Context, repo source.Repository) (bool, error) {
		if repo.ID == "2" {
			return false, errors.New("remote rejected " + fixtureToken)
		}
		return false, nil
	}}
	dest := targetFunc{id: "offsite", sync: func(_ context.Context, batch target.Batch) (int, error) {
		if len(batch.Repositories) != 1 {
			t.Errorf("target received %d repositories, want 1", len(batch.Repositories))
		}
		return len(batch.Repositories), nil
	}}
	runner := New(cfg, []source.Source{src}, g, store, logger, dest)
	if err := runner.Run(context.Background(), Incremental); err == nil {
		t.Fatal("run with a failed repository returned nil")
	}

	entries, _, _ := buf.Query(0, "", 100)
	var messages []string
	var fetching, completed int
	for _, entry := range entries {
		messages = append(messages, entry.Msg)
		if strings.Contains(fmt.Sprint(entry), fixtureToken) {
			t.Fatalf("secret appeared in log entry: %+v", entry)
		}
		switch entry.Msg {
		case "repository discovery finished":
			if entry.Level != "INFO" || entry.Attrs["sources"] != int64(1) || entry.Attrs["repositories"] != int64(2) {
				t.Errorf("discovery log: %+v", entry)
			}
		case "fetching repository":
			want := []string{"1/2", "2/2"}
			if entry.Level != "INFO" || fetching >= len(want) || entry.Attrs["progress"] != want[fetching] {
				t.Errorf("fetching log: %+v", entry)
			}
			fetching++
		case "repository updated", "repository backup failed":
			want := []string{"1/2", "2/2"}
			if completed >= len(want) || entry.Attrs["progress"] != want[completed] {
				t.Errorf("completion log: %+v", entry)
			}
			completed++
			if entry.Msg == "repository backup failed" && entry.Attrs["error"] != "remote rejected [REDACTED]" {
				t.Errorf("failed repository error was not redacted: %+v", entry)
			}
		case "syncing to storage target", "storage target sync finished":
			if entry.Level != "INFO" {
				t.Errorf("target progress should be INFO: %+v", entry)
			}
		}
	}
	for _, expected := range []string{
		"repository discovery finished",
		"fetching repository",
		"repository updated",
		"repository backup failed",
		"syncing to storage target",
		"storage target sync finished",
	} {
		if !strings.Contains(strings.Join(messages, "\n"), expected) {
			t.Errorf("missing progress log %q: %v", expected, messages)
		}
	}
	if fetching != 2 || completed != 2 {
		t.Errorf("repository progress counts: fetching=%d completed=%d", fetching, completed)
	}
}

func TestPostSyncSourceBreakersAndRouting(t *testing.T) {
	httpFailure := func(status int, limited bool) error {
		return &source.HTTPError{Status: status, RateLimited: limited, Operation: "fixture"}
	}
	for _, tc := range []struct {
		name                               string
		discovery                          error
		pull                               error
		failCount                          int
		empty, disk, postDisk, wantTargets bool
	}{
		{name: "success", wantTargets: true},
		{name: "partial", pull: errors.New("fixture fail"), failCount: 1, wantTargets: true},
		{name: "all failures", pull: errors.New("fixture fail"), failCount: 3},
		{name: "discovery unauthorized", discovery: httpFailure(401, false)},
		{name: "discovery forbidden", discovery: httpFailure(403, false)},
		{name: "discovery rate limit", discovery: httpFailure(429, true)},
		{name: "organization 404", discovery: &source.OrgNotFound{Name: "misconfigured"}},
		{name: "zero after history", empty: true},
		{name: "disk breaker", disk: true},
		{name: "disk breaker after pull", postDisk: true},
		{name: "fetch unauthorized", pull: httpFailure(401, false), failCount: 1},
		{name: "fetch forbidden", pull: httpFailure(403, false), failCount: 1, wantTargets: true},
		{name: "fetch rate limit", pull: httpFailure(429, true), failCount: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(t)
			cfg.Sources = []config.Source{{ID: "main", Targets: []string{"offsite"}}, {ID: "unrouted"}}
			cfg.Backup.MinFreeDiskMB = 1
			store := state.NewJSONStore(cfg.Backup.DataDir)
			if tc.empty {
				if err := store.Update(func(s *state.Snapshot) {
					s.Repos["main:1"] = state.Repository{SourceID: "main", RepoID: "1", LocalPath: "example.test/alice/repo-1.git", Host: "example.test"}
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Update(func(s *state.Snapshot) { s.TargetCounts["offsite"] = 7 }); err != nil {
				t.Fatal(err)
			}
			main := testSource{list: func(context.Context) ([]source.Repository, error) {
				if tc.empty {
					return nil, nil
				}
				return fixtures(3), tc.discovery
			}}
			unroutedRepo := fixtures(1)[0]
			unroutedRepo.ID, unroutedRepo.Name, unroutedRepo.FullName = "44", "unrouted", "alice/unrouted"
			unrouted := inventorySource{id: "unrouted", inventory: func() (source.Inventory, error) { return source.Filter{}.Apply([]source.Repository{unroutedRepo}), nil }}
			entries := []source.Source{main}
			if tc.wantTargets {
				entries = append(entries, unrouted)
			}
			var calls int
			g := testGit{pull: func(_ context.Context, _ source.Repository) (bool, error) {
				calls++
				if calls <= tc.failCount {
					return false, tc.pull
				}
				return false, nil
			}}
			var targetCalls int
			dest := targetFunc{id: "offsite", sync: func(_ context.Context, b target.Batch) (int, error) {
				targetCalls++
				if len(b.Repositories) != 3-tc.failCount || b.LastSuccessCount != 7 {
					t.Errorf("unexpected target batch %+v", b)
				}
				for _, repo := range b.Repositories {
					if repo.ID == "44" {
						t.Error("unrouted repository sent")
					}
				}
				return len(b.Repositories), nil
			}}
			r := New(cfg, entries, g, store, discardLog(), dest, targetFunc{id: "unused", sync: func(context.Context, target.Batch) (int, error) {
				t.Error("unconfigured route executed")
				return 0, nil
			}})
			r.freeDisk = func(string) (uint64, error) {
				if tc.disk || (tc.postDisk && calls > 0) {
					return 0, nil
				}
				return 100, nil
			}
			err := r.Run(context.Background(), Incremental)
			if (err == nil) != (tc.name == "success") || (targetCalls == 1) != tc.wantTargets {
				t.Fatalf("run=%v, targets=%d", err, targetCalls)
			}
			snapshot, err := store.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			want := 7
			if tc.wantTargets {
				want = 3 - tc.failCount
			}
			if snapshot.TargetCounts["offsite"] != want {
				t.Fatalf("baseline: %+v", snapshot.TargetCounts)
			}
		})
	}
}

func TestArchiveDisappearanceAndResume(t *testing.T) {
	cfg := testConfig(t)
	cfg.Backup.OrphanRepos = "archive"
	cfg.Sources = []config.Source{{ID: "main", Targets: []string{"cloud"}}}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	all := fixtures(3)
	selected := all
	src := inventorySource{id: "main", inventory: func() (source.Inventory, error) { return source.Inventory{All: all, Selected: selected}, nil }}
	var batch target.Batch
	dest := targetFunc{id: "cloud", sync: func(_ context.Context, b target.Batch) (int, error) { batch = b; return len(b.Repositories), nil }}
	r := New(cfg, []source.Source{src}, testGit{pull: func(context.Context, source.Repository) (bool, error) { return false, nil }}, store, discardLog(), dest)
	run := func() state.Snapshot {
		t.Helper()
		if err := r.Run(context.Background(), Incremental); err != nil {
			t.Fatal(err)
		}
		s, err := store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := run()
	for _, repo := range s.Repos {
		local := filepath.Join(cfg.Backup.DataDir, "repos", filepath.FromSlash(repo.LocalPath))
		if err := os.MkdirAll(local, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(local, "retained"), []byte(repo.RepoID), 0600); err != nil {
			t.Fatal(err)
		}
	}
	all, selected = all[:2], all[:1]
	wikiPath := "example.test/alice/repo-3.wiki.git"
	if err := os.Mkdir(filepath.Join(cfg.Backup.DataDir, "repos", filepath.FromSlash(wikiPath)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(s *state.Snapshot) {
		record := s.Repos["main:3"]
		record.WikiPath = wikiPath
		s.Repos["main:3"] = record
	}); err != nil {
		t.Fatal(err)
	}
	s = run()
	orphan := s.Repos["main:3"]
	archived := filepath.Join(cfg.Backup.DataDir, "archived", filepath.FromSlash(orphan.ArchivePath))
	if raw, err := os.ReadFile(filepath.Join(archived, "retained")); err != nil || string(raw) != "3" || orphan.Status != "archived" {
		t.Fatalf("archived=%+v %q %v", orphan, raw, err)
	}
	if info, err := os.Stat(strings.TrimSuffix(archived, ".git") + ".wiki.git"); err != nil || !info.IsDir() {
		t.Fatalf("Wiki archive: %v", err)
	}
	if s.Repos["main:2"].Status == "archived" || len(batch.Repositories) != 1 || len(batch.Archived) != 2 || batch.Archived[0] != orphan.LocalPath || batch.Archived[1] != wikiPath {
		t.Fatalf("incorrect filter and route handling: %+v %+v", s.Repos, batch)
	}
	// Simulate interruption after moving the directory but before committing its status.
	if err := store.Update(func(s *state.Snapshot) { orphan.Status = "updated"; s.Repos["main:3"] = orphan }); err != nil {
		t.Fatal(err)
	}
	if recovered := run().Repos["main:3"]; recovered.Status != "archived" || recovered.ArchivePath != orphan.ArchivePath {
		t.Fatalf("archive recovery: %+v", recovered)
	}
	if _, err := os.Stat(filepath.Join(cfg.Backup.DataDir, "repos", filepath.FromSlash(orphan.LocalPath))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestWebhookPayloadPolicyAndRedirect(t *testing.T) {
	var posts, redirects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			redirects.Add(1)
			return
		}
		posts.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || bytes.Contains(raw, []byte("DO_NOT_ECHO")) || bytes.Contains(raw, []byte("repository")) {
			t.Errorf("webhook leaked details or used wrong method: %s %v", raw, err)
		}
		var run state.Run
		if err := json.Unmarshal(raw, &run); err != nil || run.FinishedAt == nil || run.ID == "" || run.Status == "" {
			t.Errorf("webhook payload: %s %v", raw, err)
		}
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(307)
	}))
	defer srv.Close()
	cfg := testConfig(t)
	cfg.Notifications.Webhook = config.Webhook{Enabled: true, URL: srv.URL + "/incoming?secret=DO_NOT_ECHO", OnFailureOnly: true}
	var failure bool
	g := testGit{pull: func(context.Context, source.Repository) (bool, error) {
		if failure {
			return false, errors.New("DO_NOT_ECHO private repository")
		}
		return false, nil
	}}
	src := testSource{list: func(context.Context) ([]source.Repository, error) { return fixtures(1), nil }}
	r := New(cfg, []source.Source{src}, g, state.NewJSONStore(cfg.Backup.DataDir), discardLog())
	if err := r.Run(context.Background(), Incremental); err != nil || posts.Load() != 0 {
		t.Fatalf("success notification: %v", err)
	}
	failure = true
	if err := r.Run(context.Background(), Incremental); err == nil || posts.Load() != 1 {
		t.Fatalf("failure notification: %v %d", err, posts.Load())
	}
	failure = false
	r.webhook.OnFailureOnly = false
	if err := r.Run(context.Background(), Incremental); err != nil || posts.Load() != 2 || redirects.Load() != 0 {
		t.Fatalf("notification failure affected run: %v, %d, %d", err, posts.Load(), redirects.Load())
	}
}

func TestAssetsAndForgeDistributionWithRealGit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, repo := range []string{"alice/project.git", "alice/project.wiki.git", "alice/uninitialized.git", "alice/uninitialized.wiki.git", "alice/missingwiki.git", "gistfixture.git", "backup/project.git", "backup/uninitialized.git", "backup/missingwiki.git"} {
		path := filepath.Join(root, repo)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		git(t, "init", "--bare", "-b", "main", path)
	}
	work := makeCommit(t)
	git(t, "-C", work, "tag", "release")
	for _, repo := range []string{"alice/project.git", "alice/project.wiki.git", "gistfixture.git", "backup/project.git"} {
		git(t, "-C", work, "push", filepath.Join(root, repo), "main", "release")
	}
	git(t, "-C", work, "push", filepath.Join(root, "backup/project.git"), "main:refs/heads/target-only")
	var lfsCalls, pulls, pushes atomic.Int32
	var gistUpdated atomic.Bool
	repo := func(r *http.Request, id int, name string) map[string]any {
		return map[string]any{"id": id, "name": name, "owner": map[string]string{"login": "alice"}, "has_wiki": true, "clone_url": "http://" + r.Host + "/alice/" + name + ".git", "default_branch": "main", "private": true, "pushed_at": "2026-12-01T00:00:00Z"}
	}
	const sourceToken, targetToken = "SOURCE_PRIVATE_CREDENTIAL", "FORGE_PRIVATE_CREDENTIAL"
	backend := gitHTTPBackend(t, root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encode := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
		check := func(want string) {
			if r.Header.Get("Authorization") != want || r.UserAgent() != version.UserAgent {
				t.Errorf("missing auth or user agent for %s: %s", r.URL.Path, r.UserAgent())
			}
		}
		switch r.URL.Path {
		case "/user/repos":
			check("Bearer " + sourceToken)
			encode([]any{repo(r, 1, "project"), repo(r, 2, "uninitialized"), repo(r, 3, "missingwiki")})
		case "/gists":
			check("Bearer " + sourceToken)
			description := "some description with " + sourceToken
			if gistUpdated.Load() {
				description = "new description"
			}
			encode([]any{map[string]any{"id": "gistfixture", "git_pull_url": "http://" + r.Host + "/gistfixture.git", "description": description, "public": false}})
		case "/user/starred":
			check("Bearer " + sourceToken)
			encode([]any{map[string]any{"repo": map[string]string{"full_name": "alice/public", "html_url": "https://github.com/alice/public", "description": sourceToken}, "starred_at": "2026-12-01T11:00:00Z"}})
		case "/api/v1/user":
			check("token " + targetToken)
			encode(map[string]string{"login": "alice"})
		case "/api/v1/repos/backup/project", "/api/v1/repos/backup/uninitialized", "/api/v1/repos/backup/missingwiki":
			check("token " + targetToken)
			name := filepath.Base(r.URL.Path)
			encode(map[string]any{"name": name, "owner": map[string]string{"login": "backup"}, "clone_url": "http://" + r.Host + "/backup/" + name + ".git", "private": true})
		case "/api/v1/user/repos":
			check("token " + targetToken)
			encode([]any{map[string]any{"id": 1, "name": "project", "owner": map[string]string{"login": "backup"}, "private": true, "clone_url": "http://" + r.Host + "/backup/project.git"}})
		default:
			if strings.HasPrefix(r.URL.Path, "/backup/") {
				check("Basic " + base64.StdEncoding.EncodeToString([]byte("alice:"+targetToken)))
				pushes.Add(1)
			} else {
				check("Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+sourceToken)))
				pulls.Add(1)
			}
			if strings.HasPrefix(r.URL.Path, "/alice/missingwiki.wiki.git/") {
				w.WriteHeader(404)
				return
			}
			backend.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	src, err := githubsource.New(githubsource.Options{ID: "github", Token: sourceToken, BaseURL: srv.URL, IncludeForks: true, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	forge, err := forgesource.New(forgesource.Options{ID: "forge", Token: targetToken, BaseURL: srv.URL, Filter: source.Filter{ExcludeOrgs: []string{"backup"}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.Backup.SkipUnchanged, cfg.Backup.VerifyOnFull = true, true
	cfg.Sources = []config.Source{{ID: "github", IncludeWikis: true, IncludeLFS: true, IncludeGists: true, IncludeStarred: true, Targets: []string{"forge"}}, {ID: "forge", ExcludeOrgs: []string{"backup"}}}
	// Delegate ordinary Git commands to real Git and stub only the optional LFS extension.
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "lfs")
	stub := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(stub, []byte(`#!/bin/sh
case "$*" in
*'lfs fetch --all')
[ "$GIT_CONFIG_VALUE_0" = 'Authorization: Basic `+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+sourceToken))+`' ] || exit 9
printf '.\n' >> '`+marker+`'
exit 0;;
esac
exec '`+gitPath+`' "$@"
`), 0700); err != nil {
		t.Fatal(err)
	}
	client := gitcmd.NewWithBinary(stub)
	dest, err := forgetarget.New(forgetarget.Options{ID: "forge", BaseURL: srv.URL, Token: targetToken, Owner: "backup"}, client)
	if err != nil {
		t.Fatal(err)
	}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	runner := New(cfg, []source.Source{src, forge}, client, store, discardLog(), dest)
	if err := runner.Run(ctx, Full); err != nil {
		snap, _ := store.Snapshot()
		t.Fatalf("%v: %+v", err, snap.Repos)
	}
	localRoot := filepath.Join(cfg.Backup.DataDir, "repos", "127.0.0.1", "alice")
	local := filepath.Join(localRoot, "project.git")
	git(t, "-C", local, "update-ref", "refs/pull/42/head", "refs/heads/main")
	for _, name := range []string{"missingwiki.wiki.git", "uninitialized.wiki.git"} {
		if _, err := os.Stat(filepath.Join(localRoot, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected Wiki backup %s: %v", name, err)
		}
	}
	git(t, "-C", filepath.Join(localRoot, "project.wiki.git"), "rev-parse", "refs/heads/main")
	git(t, "-C", work, "commit", "--allow-empty", "-m", "gist and wiki update")
	git(t, "-C", work, "push", filepath.Join(root, "gistfixture.git"), "main")
	git(t, "-C", work, "push", filepath.Join(root, "alice/project.wiki.git"), "main")
	gistUpdated.Store(true)
	if err := runner.Run(ctx, Incremental); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(marker); err != nil {
		t.Fatal(err)
	} else {
		lfsCalls.Store(int32(bytes.Count(raw, []byte("\n"))))
	}
	if lfsCalls.Load() != 5 || pushes.Load() == 0 || pulls.Load() == 0 {
		t.Fatalf("requests: LFS=%d push=%d pull=%d", lfsCalls.Load(), pushes.Load(), pulls.Load())
	}
	expected := git(t, "-C", work, "rev-parse", "HEAD")
	gist := filepath.Join(cfg.Backup.DataDir, "gists", "127.0.0.1", "gistfixture.git")
	for _, dir := range []string{gist, filepath.Join(localRoot, "project.wiki.git")} {
		if got := git(t, "-C", dir, "rev-parse", "refs/heads/main"); got != expected {
			t.Fatalf("%s was not updated", dir)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(gist, "gist_meta.json")); err != nil || !bytes.Contains(raw, []byte("new description")) {
		t.Fatalf("gist metadata: %s %v", raw, err)
	}
	if raw, err := os.ReadFile(filepath.Join(cfg.Backup.DataDir, "account", "github", "starred.json")); err != nil || !bytes.Contains(raw, []byte("2026-12-01T11:00:00Z")) || !bytes.Contains(raw, []byte("[REDACTED]")) {
		t.Fatalf("starred: %s %v", raw, err)
	}
	if got := git(t, "-C", filepath.Join(root, "backup", "project.git"), "for-each-ref", "--format=%(refname)"); got != "refs/heads/main\nrefs/heads/target-only\nrefs/tags/release" {
		t.Fatalf("unexpected target refs: %s", got)
	}
	assertNoCredentials(t, cfg.Backup.DataDir, sourceToken, targetToken, base64.StdEncoding.EncodeToString([]byte("alice:"+targetToken)), base64.StdEncoding.EncodeToString([]byte("x-access-token:"+sourceToken)))
}

func gitHTTPBackend(t *testing.T, root string) http.Handler {
	t.Helper()
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return &cgi.Handler{Path: binary, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=fixture"}, Stderr: io.Discard}
}

func makeCommit(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	git(t, "init", "-b", "main", work)
	git(t, "-C", work, "config", "user.name", "Fixture")
	git(t, "-C", work, "config", "user.email", "fixture@example.test")
	git(t, "-C", work, "commit", "--allow-empty", "-m", "fixture")
	return work
}

func assertNoCredentials(t *testing.T, root string, secrets ...string) {
	t.Helper()
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, secret := range secrets {
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("credential written to %s", path)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestVerifiedRepairAndQuarantineRetention(t *testing.T) {
	root := t.TempDir()
	upstream := filepath.Join(root, "alice", "repo-1.git")
	if err := os.MkdirAll(filepath.Dir(upstream), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, "init", "--bare", "-b", "main", upstream)
	work := makeCommit(t)
	git(t, "-C", work, "push", upstream, "main")
	var failed atomic.Bool
	backend := gitHTTPBackend(t, root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failed.Load() {
			w.WriteHeader(404)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer srv.Close()
	repo := fixtures(1)[0]
	repo.Host, repo.CloneURL, repo.DefaultBranch = "127.0.0.1", srv.URL+"/alice/repo-1.git", "main"
	cfg := testConfig(t)
	cfg.Backup.VerifyOnFull, cfg.Backup.RepairAfterFailures = true, 3
	store := state.NewJSONStore(cfg.Backup.DataDir)
	client := gitcmd.New()
	r := New(cfg, []source.Source{testSource{list: func(context.Context) ([]source.Repository, error) { return []source.Repository{repo}, nil }}}, client, store, discardLog())
	ctx := context.Background()
	if err := r.Run(ctx, Full); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(cfg.Backup.DataDir, "repos", "127.0.0.1", "alice", "repo-1.git")
	corrupt := func(i int) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(local, "refs", "heads", "broken"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(local, "corruption-marker"), []byte(fmt.Sprint(i)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	corrupt(0)
	failed.Store(true)
	if err := r.Run(ctx, Full); err == nil {
		t.Fatal("failed repair unexpectedly succeeded")
	}
	if raw, err := os.ReadFile(filepath.Join(local, "corruption-marker")); err != nil || string(raw) != "0" {
		t.Fatalf("backup lost following failed repair: %s %v", raw, err)
	}
	failed.Store(false)
	q := filepath.Join(cfg.Backup.DataDir, "corrupted")
	for i := 1; i <= 4; i++ {
		corrupt(i)
		if err := r.Run(ctx, Full); err != nil {
			t.Fatal(err)
		}
		if err := client.Verify(ctx, local); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(local, "corruption-marker")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("corrupt copy still active")
		}
	}
	entries, err := os.ReadDir(q)
	if err != nil || len(entries) != 3 {
		t.Fatalf("quarantine: %v %v", entries, err)
	}
	for i, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(q, entry.Name(), "corruption-marker"))
		if err != nil || string(raw) != fmt.Sprint(i+2) {
			t.Fatalf("quarantine history %s %v", raw, err)
		}
	}
	// Interrupt between moving the old repository and installing the verified clone.
	staged := local + repairSuffix
	if _, err := client.Pull(ctx, staged, repo, source.Credentials{}, false, false); err != nil {
		t.Fatal(err)
	}
	name := "main-1-" + time.Now().UTC().Format(repairStamp)
	if err := atomicfile.WriteJSON(filepath.Join(q, name+".repair.json"), repairRecord{Local: "127.0.0.1/alice/repo-1.git", Corrupted: name}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(local, filepath.Join(q, name)); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(ctx, Incremental); err != nil {
		t.Fatal(err)
	}
	if err := client.Verify(ctx, local); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(q); err != nil || len(entries) != 3 {
		t.Fatalf("quarantine after recovery: %v %v", entries, err)
	}
}

func TestConsecutiveFailuresTriggerRepairAtThreshold(t *testing.T) {
	for _, threshold := range []int{0, 3} {
		t.Run(fmt.Sprint(threshold), func(t *testing.T) {
			cfg := testConfig(t)
			cfg.Backup.RepairAfterFailures = threshold
			store := state.NewJSONStore(cfg.Backup.DataDir)
			repo := fixtures(1)[0]
			local := filepath.Join(cfg.Backup.DataDir, "repos", "example.test", "alice", "repo-1.git")
			if err := os.MkdirAll(local, 0700); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if err := store.Update(func(s *state.Snapshot) {
				s.Repos["main:1"] = state.Repository{SourceID: "main", RepoID: repo.ID, Host: repo.Host,
					FullName: repo.FullName, LocalPath: "example.test/alice/repo-1.git", LastFullFetchAt: &now, ConsecutiveFailures: 1, Status: "failed"}
			}); err != nil {
				t.Fatal(err)
			}
			g := &repairFixtureGit{}
			r := New(cfg, []source.Source{testSource{list: func(context.Context) ([]source.Repository, error) { return []source.Repository{repo}, nil }}}, g, store, discardLog())
			if err := r.Run(context.Background(), Incremental); err == nil || g.repairCalls != 0 {
				t.Fatalf("repaired below threshold: %v", err)
			}
			err := r.Run(context.Background(), Incremental)
			if threshold == 0 && (err == nil || g.repairCalls != 0) {
				t.Fatalf("repair ran while disabled: %v", err)
			}
			if threshold != 0 && (err != nil || g.repairCalls != 1 || g.verifyCalls != 1) {
				t.Fatalf("repair not verified at threshold: %v %+v", err, g)
			}
		})
	}
}

type repairFixtureGit struct {
	testGit
	repairCalls, verifyCalls int
	pullErr                  error
	verifyErr                error
}

func (g *repairFixtureGit) Pull(_ context.Context, dir string, _ source.Repository, _ source.Credentials, _, _ bool) (bool, error) {
	if !strings.HasSuffix(dir, repairSuffix) {
		if g.pullErr != nil {
			return false, g.pullErr
		}
		return false, errors.New("fixture fetch failure")
	}
	g.repairCalls++
	return false, os.Mkdir(dir, 0700)
}

func TestInvalidBareRepoRepairsImmediatelyOnIncremental(t *testing.T) {
	for _, threshold := range []int{0, 3} {
		t.Run(fmt.Sprint(threshold), func(t *testing.T) {
			cfg := testConfig(t)
			cfg.Backup.RepairAfterFailures = threshold
			store := state.NewJSONStore(cfg.Backup.DataDir)
			repo := fixtures(1)[0]
			local := filepath.Join(cfg.Backup.DataDir, "repos", "example.test", "alice", "repo-1.git")
			if err := os.MkdirAll(local, 0700); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if err := store.Update(func(s *state.Snapshot) {
				s.Repos["main:1"] = state.Repository{
					SourceID: "main", RepoID: repo.ID, Host: repo.Host,
					FullName: repo.FullName, LocalPath: "example.test/alice/repo-1.git",
					LastFullFetchAt: &now, ConsecutiveFailures: 0, Status: "updated",
				}
			}); err != nil {
				t.Fatal(err)
			}
			g := &repairFixtureGit{pullErr: gitcmd.ErrInvalidBareRepo}
			r := New(cfg, []source.Source{testSource{list: func(context.Context) ([]source.Repository, error) { return []source.Repository{repo}, nil }}}, g, store, discardLog())
			err := r.Run(context.Background(), Incremental)
			if threshold == 0 {
				if err == nil || g.repairCalls != 0 {
					t.Fatalf("expected repair disabled when threshold=0: err=%v calls=%d", err, g.repairCalls)
				}
				return
			}
			if err != nil || g.repairCalls != 1 || g.verifyCalls != 1 {
				t.Fatalf("expected immediate repair on invalid bare repo: err=%v git=%+v", err, g)
			}
			q, err := os.ReadDir(filepath.Join(cfg.Backup.DataDir, "corrupted"))
			if err != nil || len(q) != 1 {
				t.Fatalf("expected broken repo quarantined: %v %v", q, err)
			}
		})
	}
}
func (g *repairFixtureGit) Verify(_ context.Context, dir string) error {
	g.verifyCalls++
	if !strings.HasSuffix(dir, repairSuffix) {
		return errors.New("only staging should be verified during incremental repair")
	}
	return g.verifyErr
}

func TestWebhookTimeout(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(7 * time.Second):
		}
	}))
	defer srv.Close()
	cfg := testConfig(t)
	cfg.Notifications.Webhook = config.Webhook{Enabled: true, URL: srv.URL}
	r := New(cfg, nil, nil, state.NewJSONStore(cfg.Backup.DataDir), discardLog())
	start := time.Now()
	if err := r.Run(context.Background(), Incremental); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 4500*time.Millisecond || elapsed > 6500*time.Millisecond {
		t.Fatalf("webhook timeout %s", elapsed)
	}
	select {
	case <-started:
	default:
		t.Fatal("webhook was not dispatched")
	}
}

func TestRepairRefusesUnverifiedCandidate(t *testing.T) {
	cfg := testConfig(t)
	cfg.Backup.RepairAfterFailures = 1
	store := state.NewJSONStore(cfg.Backup.DataDir)
	repo := fixtures(1)[0]
	localPath := "example.test/alice/repo-1.git"
	local := filepath.Join(cfg.Backup.DataDir, "repos", filepath.FromSlash(localPath))
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(local, "original")
	if err := os.WriteFile(marker, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := store.Update(func(s *state.Snapshot) {
		s.Repos["main:1"] = state.Repository{SourceID: "main", RepoID: repo.ID, Host: repo.Host,
			FullName: repo.FullName, LocalPath: localPath, LastFullFetchAt: &now, Status: "failed", ConsecutiveFailures: 1}
	}); err != nil {
		t.Fatal(err)
	}
	git := &repairFixtureGit{verifyErr: errors.New("candidate fsck failed")}
	r := New(cfg, []source.Source{testSource{list: func(context.Context) ([]source.Repository, error) { return []source.Repository{repo}, nil }}}, git, store, discardLog())
	if err := r.Run(context.Background(), Incremental); err == nil || git.repairCalls != 1 || git.verifyCalls != 1 {
		t.Fatalf("candidate verification: %v", err)
	}
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "original" {
		t.Fatalf("old backup lost: %v", err)
	}
	if _, err := os.Stat(local + repairSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed candidate remains: %v", err)
	}
}
