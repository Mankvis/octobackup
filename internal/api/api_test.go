package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/logbuf"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
)

type pausedSource struct{}

func (pausedSource) ID() string                      { return "main" }
func (pausedSource) Credentials() source.Credentials { return source.Credentials{} }
func (pausedSource) List(ctx context.Context) ([]source.Repository, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestHTTPWithLiveRunner(t *testing.T) {
	cfg := config.Config{Backup: config.Backup{DataDir: t.TempDir(), MaxConcurrency: 1, RepoTimeout: time.Second}, HTTP: config.HTTP{BindAddr: "127.0.0.1:8080", Token: "fixture-api-token"}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := state.NewJSONStore(cfg.Backup.DataDir)
	if err := store.Update(func(s *state.Snapshot) {
		s.LastRun = &state.Run{Status: "failed", Error: "private failure details"}
		s.Repos["main:1"] = state.Repository{FullName: "alice/secret-repo", Private: true, LastError: "private failure details"}
	}); err != nil {
		t.Fatal(err)
	}
	r := backup.New(cfg, []source.Source{pausedSource{}}, nil, store, logger)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); r.Wait() }()
	server := New(ctx, cfg.HTTP, r, logger)
	if server.ReadHeaderTimeout != 5*time.Second || server.ReadTimeout != 10*time.Second || server.WriteTimeout != 15*time.Second || server.IdleTimeout != 60*time.Second {
		t.Fatalf("unexpected timeouts: %+v", server)
	}
	httpServer := httptest.NewServer(server.Handler)
	defer httpServer.Close()
	request := func(method, path, body, auth string, want int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(method, httpServer.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		response, err := httpServer.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want {
			t.Fatalf("%s %s: status %d body %q err %v", method, path, response.StatusCode, data, err)
		}
		return response.Header, string(data)
	}
	bearer := "Bearer " + cfg.HTTP.Token
	request("GET", "/healthz", "", "", 200)
	request("GET", "/status", "", "", 401)
	request("GET", "/status", "", "Bearer wrong", 401)
	_, body := request("GET", "/status", "", bearer, 200)
	if !strings.Contains(body, "alice/secret-repo") || !strings.Contains(body, "private failure details") {
		t.Fatal(body)
	}
	request("POST", "/trigger", "", "", 401)
	for _, bad := range []string{`{"mode":"typo"}`, `{"bad":true}`, `{} {}`, `null`, strings.Repeat(" ", 1025)} {
		request("POST", "/trigger", bad, bearer, 400)
	}
	_, body = request("POST", "/trigger", `{"mode":"full"}`, bearer, 202)
	var accepted struct {
		ID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &accepted); err != nil || accepted.ID == "" {
		t.Fatalf("accepted: %s %v", body, err)
	}
	headers, body := request("POST", "/trigger", "", bearer, 409)
	var conflict backup.ConflictError
	if err := json.Unmarshal([]byte(body), &conflict); err != nil || conflict.RunID != accepted.ID || conflict.RetryAfter <= 0 || headers.Get("Retry-After") == "" {
		t.Fatalf("conflict: %s %v", body, err)
	}
	if active := r.Active(); active == nil || active.Mode != "full" {
		t.Fatalf("active: %+v", active)
	}
	competing := backup.New(cfg, nil, nil, store, logger)
	competingHTTP := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/trigger", nil)
	req.Header.Set("Authorization", bearer)
	New(ctx, cfg.HTTP, competing, logger).Handler.ServeHTTP(competingHTTP, req)
	if competingHTTP.Code != 409 || !strings.Contains(competingHTTP.Body.String(), accepted.ID) {
		t.Fatalf("shared data lock: %d %s", competingHTTP.Code, competingHTTP.Body)
	}
}

func TestUnauthenticatedSummary(t *testing.T) {
	cfg := config.Config{Backup: config.Backup{DataDir: t.TempDir()}, HTTP: config.HTTP{BindAddr: "0.0.0.0:8080"}}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	store := state.NewJSONStore(cfg.Backup.DataDir)
	if err := store.Update(func(s *state.Snapshot) {
		s.LastRun = &state.Run{ID: "hidden-run-id", Status: "failed", Error: "sensitive error", Summary: state.Summary{Total: 1, Failed: 1}}
		s.Repos["main:1"] = state.Repository{FullName: "secret-repo", Private: true, LocalPath: "hidden-path"}
	}); err != nil {
		t.Fatal(err)
	}
	runner := backup.New(cfg, nil, nil, store, logger)
	server := New(context.Background(), cfg.HTTP, runner, logger)
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Fatal("missing non-loopback warning")
	}
	w := httptest.NewRecorder()
	server.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/status", nil))
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers: %+v", w.Header())
	}
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"repo_count":1`) || !strings.Contains(body, `"failed":1`) {
		t.Fatal(body)
	}
	for _, hidden := range []string{"secret-repo", "sensitive error", "hidden-path", "hidden-run-id", "recent_runs", "main:1"} {
		if strings.Contains(body, hidden) {
			t.Fatalf("leaked %q in %s", hidden, body)
		}
	}
	w = httptest.NewRecorder()
	server.Handler.ServeHTTP(w, httptest.NewRequest("POST", "/trigger", nil))
	if w.Code != 403 {
		t.Fatalf("uncredentialed trigger: %d", w.Code)
	}
}

func TestV1WebUIEndpointsSessionCSRFAndRateLimit(t *testing.T) {
	cfg := config.Config{
		Backup: config.Backup{DataDir: t.TempDir(), MaxConcurrency: 1, RepoTimeout: time.Second},
		HTTP:   config.HTTP{BindAddr: "127.0.0.1:8080", Token: "fixture-api-token"},
	}
	buf := logbuf.NewBuffer(10, logbuf.NewRedactor(cfg))
	logger := slog.New(logbuf.NewRingHandler(slog.NewTextHandler(io.Discard, nil), buf))
	logger.Info("backup started", "repository", "alice/demo")
	logger.Warn("retrying", "token", "fixture-api-token")

	store := state.NewJSONStore(cfg.Backup.DataDir)
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	if err := store.Update(func(s *state.Snapshot) {
		s.LastRun = &state.Run{ID: "r1", Mode: "incremental", Status: "partial_success", StartedAt: now, Summary: state.Summary{Total: 3, Updated: 1, Empty: 1, Failed: 1}, Error: "1 repo failed"}
		s.RecentRuns = []state.Run{*s.LastRun}
		s.TargetCounts["oss"] = 2
		s.Repos["gh:1"] = state.Repository{SourceID: "gh", Host: "github.com", RepoID: "1", FullName: "alice/zeta", Private: true, Status: "updated", LocalPath: "github.com/alice/zeta.git", WikiPath: "github.com/alice/zeta.wiki.git", SnapshotFallback: true}
		s.Repos["gh:2"] = state.Repository{SourceID: "gh", Host: "github.com", RepoID: "2", FullName: "alice/alpha", Private: false, Status: "failed", ConsecutiveFailures: 2, LastError: "HTTP 403", LocalPath: "github.com/alice/alpha.git"}
		s.Repos["gt:3"] = state.Repository{SourceID: "gt", Host: "git.local", RepoID: "3", FullName: "alice/beta", Private: false, Status: "empty", LocalPath: "git.local/alice/beta.git"}
	}); err != nil {
		t.Fatal(err)
	}

	runner := backup.New(cfg, []source.Source{pausedSource{}}, nil, store, logger)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); runner.Wait() }()

	next := now.Add(24 * time.Hour)
	uiFS := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><html><body>octo-ui</body></html>")}}
	srv := NewWithOptions(ctx, Options{
		HTTP:     cfg.HTTP,
		DataDir:  cfg.Backup.DataDir,
		Sources:  []SourceInfo{{ID: "gh", Type: "github"}, {ID: "gt", Type: "gitea"}},
		Targets:  []TargetInfo{{ID: "oss", Type: "rclone"}},
		Schedule: ScheduleInfo{Enabled: true, Cron: "0 3 * * *", NextRun: func() *time.Time { return &next }},
		Runner:   runner,
		Logs:     buf,
		WebUI:    uiFS,
		Logger:   logger,
	})

	// 1. Unauthenticated /api/v1/meta hides schedule/data_dir and reports authenticated=false.
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/meta", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authenticated":false`) || !strings.Contains(w.Body.String(), `"webui_enabled":true`) || strings.Contains(w.Body.String(), "cron") {
		t.Fatalf("meta unauth: %d %s", w.Code, w.Body.String())
	}

	// 2. Unauthenticated /api/v1/status returns redacted summary; /repos, /runs, /logs return 401.
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/status", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "alice/zeta") || strings.Contains(w.Body.String(), "1 repo failed") {
		t.Fatalf("status v1 unauth leaked: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/v1/repos", "/api/v1/runs", "/api/v1/logs"} {
		w = httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 401 {
			t.Fatalf("%s unauth: got %d want 401", path, w.Code)
		}
	}

	// 3. Unknown /api/* returns JSON 404 (not SPA HTML).
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/nope", nil))
	if w.Code != 404 || !strings.Contains(w.Body.String(), `"not found"`) {
		t.Fatalf("api 404: %d %s", w.Code, w.Body.String())
	}

	// 4. Login issues HttpOnly SameSite=Strict Cookie (and Secure when X-Forwarded-Proto: https).
	loginReq := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"token":"fixture-api-token"}`))
	loginReq.RemoteAddr = "127.0.0.1:54321"
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, loginReq)
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected cookie: %+v", cookies)
	}
	sessionCookie := cookies[0]

	// 5. Authenticated /api/v1/meta and lean /api/v1/status DTO (no embedded repos map).
	req := httptest.NewRequest("GET", "/api/v1/meta", nil)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authenticated":true`) {
		t.Fatalf("meta auth: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("GET", "/api/v1/status", nil)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"last_synced_count":2`) || !strings.Contains(w.Body.String(), `"next_run_at"`) || strings.Contains(w.Body.String(), `"alice/zeta"`) {
		t.Fatalf("status v1 auth: %d %s", w.Code, w.Body.String())
	}

	// 6. /api/v1/repos returns failed-first deterministic order and supports filters.
	req = httptest.NewRequest("GET", "/api/v1/repos", nil)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	var reposResp struct {
		Total int `json:"total"`
		Repos []struct {
			FullName         string `json:"full_name"`
			Status           string `json:"status"`
			SnapshotFallback bool   `json:"snapshot_fallback"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reposResp); err != nil || reposResp.Total != 3 || reposResp.Repos[0].FullName != "alice/alpha" || reposResp.Repos[1].FullName != "alice/beta" {
		t.Fatalf("repos sort: %s %v", w.Body.String(), err)
	}
	if !reposResp.Repos[2].SnapshotFallback {
		t.Fatalf("archive fallback flag missing from repo DTO: %s", w.Body.String())
	}

	// 7. /api/v1/logs returns redacted entries.
	req = httptest.NewRequest("GET", "/api/v1/logs?since=0", nil)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "fixture-api-token") || !strings.Contains(w.Body.String(), "alice/demo") {
		t.Fatalf("logs: %d %s", w.Code, w.Body.String())
	}

	// 8. Cookie-authenticated POST /api/v1/trigger enforces CSRF header.
	req = httptest.NewRequest("POST", "/api/v1/trigger", strings.NewReader(`{"mode":"incremental"}`))
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("expected 403 without CSRF header, got %d", w.Code)
	}
	req = httptest.NewRequest("POST", "/api/v1/trigger", strings.NewReader(`{"mode":"incremental"}`))
	req.AddCookie(sessionCookie)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 202 {
		t.Fatalf("expected 202 with CSRF header, got %d %s", w.Code, w.Body.String())
	}

	// 9. Logout revokes session cookie.
	req = httptest.NewRequest("POST", "/api/v1/auth/logout", nil)
	req.AddCookie(sessionCookie)
	req.Header.Set(csrfHeaderName, csrfHeaderValue)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("logout: %d", w.Code)
	}
	req = httptest.NewRequest("GET", "/api/v1/repos", nil)
	req.AddCookie(sessionCookie)
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("revoked session still worked: %d", w.Code)
	}

	// 10. Login rate limiting triggers 429 after 10 failures from the same RemoteAddr host (ignoring spoofed X-Forwarded-For).
	for i := 0; i < 10; i++ {
		bad := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"token":"wrong"}`))
		bad.RemoteAddr = "198.51.100.7:12345"
		bad.Header.Set("X-Forwarded-For", "203.0.113."+string(rune('1'+i)))
		w = httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, bad)
		if w.Code != 401 {
			t.Fatalf("attempt %d: got %d want 401", i+1, w.Code)
		}
	}
	bad := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"token":"wrong"}`))
	bad.RemoteAddr = "198.51.100.7:55555"
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, bad)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 rate limit, got %d %s", w.Code, w.Body.String())
	}

	// 11. SPA route serves embedded WebUI HTML.
	w = httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/repos", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "octo-ui") {
		t.Fatalf("SPA serve: %d %s", w.Code, w.Body.String())
	}
}

func TestStatusV1AggregatesAccountTasks(t *testing.T) {
	cfg := config.Config{
		Accounts: []config.Account{{ID: "shared", Name: "Shared", Type: "github"}},
		Sources:  []config.Source{{ID: "task-a", Name: "A", AccountID: "shared", Type: "github"}, {ID: "task-b", AccountID: "shared", Type: "github"}},
		Backup:   config.Backup{DataDir: t.TempDir()}, HTTP: config.HTTP{BindAddr: "127.0.0.1:8080", Token: "api"},
	}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	now := time.Now().UTC()
	if err := store.Update(func(s *state.Snapshot) {
		s.SourceAccounts["shared"] = state.SourceAccount{Username: "alice", Email: "a@example.com"}
		s.Repos["task-a:1"] = state.Repository{SourceID: "task-a", FullName: "alice/one", Status: "updated", LastSuccessAt: &now}
		s.Repos["task-b:2"] = state.Repository{SourceID: "task-b", FullName: "alice/two", Status: "failed", LastError: "denied", ConsecutiveFailures: 1}
	}); err != nil {
		t.Fatal(err)
	}
	ctrl := &stubConfigCtrl{cfg: cfg}
	h := NewWithOptions(context.Background(), Options{HTTP: cfg.HTTP, Runner: statusRunner{store: store}, ConfigController: ctrl}).Handler
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Header.Set("Authorization", "Bearer api")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Accounts []struct {
			ID        string `json:"id"`
			RepoCount int    `json:"repo_count"`
			Failed    int    `json:"failed_count"`
			Username  string `json:"username"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Accounts) != 1 || body.Accounts[0].ID != "shared" || body.Accounts[0].RepoCount != 2 || body.Accounts[0].Failed != 1 || body.Accounts[0].Username != "alice" {
		t.Fatalf("account aggregate: %+v", body.Accounts)
	}
}

type stubRepoDeleter struct {
	result DeleteReposResult
	err    error
	keys   []string
	files  bool
}

func (d *stubRepoDeleter) DeleteRepos(_ context.Context, keys []string, deleteFiles bool) (DeleteReposResult, error) {
	d.keys = append([]string(nil), keys...)
	d.files = deleteFiles
	return d.result, d.err
}

func TestDeleteReposAuthValidationAndConflict(t *testing.T) {
	cfg := config.Config{Backup: config.Backup{DataDir: t.TempDir()}, HTTP: config.HTTP{BindAddr: "127.0.0.1:8080", Token: "api"}}
	deleter := &stubRepoDeleter{result: DeleteReposResult{Deleted: 2, DeletedFiles: 1, KeptSharedFiles: 1}}
	server := NewWithOptions(context.Background(), Options{HTTP: cfg.HTTP, Runner: statusRunner{store: state.NewJSONStore(cfg.Backup.DataDir)}, RepoDeleter: deleter})
	request := func(body string, auth bool, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/repos/delete", strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer api")
		}
		if csrf {
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "invalid-session"})
			req.Header.Set(csrfHeaderName, csrfHeaderValue)
		}
		w := httptest.NewRecorder()
		server.Handler.ServeHTTP(w, req)
		return w
	}
	if got := request(`{"keys":["a"]}`, false, false).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated deletion: got %d want 401", got)
	}
	// Use a real session to exercise the cookie-only CSRF check.
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"token":"api"}`))
	login.RemoteAddr = "127.0.0.1:1234"
	loginW := httptest.NewRecorder()
	server.Handler.ServeHTTP(loginW, login)
	if loginW.Code != http.StatusOK {
		t.Fatalf("login: %d %s", loginW.Code, loginW.Body.String())
	}
	cookie := loginW.Result().Cookies()[0]
	csrfReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos/delete", strings.NewReader(`{"keys":["a"]}`))
	csrfReq.AddCookie(cookie)
	csrfW := httptest.NewRecorder()
	server.Handler.ServeHTTP(csrfW, csrfReq)
	if csrfW.Code != http.StatusForbidden {
		t.Fatalf("cookie without CSRF: %d %s", csrfW.Code, csrfW.Body.String())
	}

	for _, payload := range []string{
		`{`,
		`{"keys":[]}`,
		`{"keys":[" "]}`,
		`{"keys":["a"],"unknown":true}`,
		`{"keys":["a"]} {}`,
	} {
		w := request(payload, true, false)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("payload %q: got %d %s", payload, w.Code, w.Body.String())
		}
	}
	var tooMany strings.Builder
	tooMany.WriteString(`{"keys":[`)
	for i := 0; i < 501; i++ {
		if i > 0 {
			tooMany.WriteByte(',')
		}
		fmt.Fprintf(&tooMany, `"k%d"`, i)
	}
	tooMany.WriteString(`]}`)
	if w := request(tooMany.String(), true, false); w.Code != http.StatusBadRequest {
		t.Fatalf("501 keys: got %d %s", w.Code, w.Body.String())
	}
	w := request(`{"keys":[" a ","a","b"],"delete_files":true}`, true, false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":2`) || !strings.Contains(w.Body.String(), `"kept_shared_files":1`) {
		t.Fatalf("delete response: %d %s", w.Code, w.Body.String())
	}
	if len(deleter.keys) != 2 || deleter.keys[0] != "a" || deleter.keys[1] != "b" || !deleter.files {
		t.Fatalf("deduped call: keys=%v deleteFiles=%v", deleter.keys, deleter.files)
	}

	deleter.err = &backup.ConflictError{RunID: "run-1", RetryAfter: 15}
	w = request(`{"keys":["a"]}`, true, false)
	var conflict map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || w.Code != http.StatusConflict || w.Header().Get("Retry-After") != "15" || conflict["run_id"] != "run-1" || conflict["retry_after"] != float64(15) || conflict["error"] == nil {
		t.Fatalf("conflict response: %d headers=%v body=%s err=%v", w.Code, w.Header(), w.Body.String(), err)
	}
}

func TestReposReportsOrphanSourcesAndAvailableSources(t *testing.T) {
	cfg := config.Config{Sources: []config.Source{{ID: "live", Type: "github"}}}
	store := state.NewJSONStore(t.TempDir())
	if err := store.Update(func(s *state.Snapshot) {
		s.Repos["live:1"] = state.Repository{SourceID: "live", FullName: "alice/live"}
		s.Repos["old:2"] = state.Repository{SourceID: "old", FullName: "alice/old"}
		s.Repos["gone:3"] = state.Repository{SourceID: "gone", FullName: "alice/gone"}
	}); err != nil {
		t.Fatal(err)
	}
	server := NewWithOptions(context.Background(), Options{
		HTTP:   config.HTTP{BindAddr: "127.0.0.1:8080", Token: "api"},
		Runner: statusRunner{store: store}, ConfigController: &stubConfigCtrl{cfg: cfg},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	req.Header.Set("Authorization", "Bearer api")
	w := httptest.NewRecorder()
	server.Handler.ServeHTTP(w, req)
	var body struct {
		AvailableSources []string `json:"available_sources"`
		Repos            []struct {
			SourceID     string `json:"source_id"`
			OrphanSource bool   `json:"orphan_source"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
		t.Fatalf("repos response: %d %s %v", w.Code, w.Body.String(), err)
	}
	if len(body.AvailableSources) != 3 || body.AvailableSources[0] != "gone" || body.AvailableSources[1] != "live" || body.AvailableSources[2] != "old" {
		t.Fatalf("available sources: %v", body.AvailableSources)
	}
	orphans := map[string]bool{}
	for _, repo := range body.Repos {
		orphans[repo.SourceID] = repo.OrphanSource
	}
	if orphans["live"] || !orphans["old"] || !orphans["gone"] {
		t.Fatalf("orphan flags: %v", orphans)
	}
}

type statusRunner struct{ store state.StateStore }

func (r statusRunner) Start(context.Context, string) (string, error) { return "", nil }
func (statusRunner) Active() *backup.ActiveRun                       { return nil }
func (r statusRunner) Snapshot() (state.Snapshot, error)             { return r.store.Snapshot() }
