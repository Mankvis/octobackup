package gitea

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target"
	"github.com/Mankvis/octobackup/internal/version"
)

type pushFunc func(context.Context, string, string, source.Credentials) error

func (f pushFunc) Push(ctx context.Context, dir, remote string, creds source.Credentials) error {
	return f(ctx, dir, remote, creds)
}

func TestGiteaTargetVisibility(t *testing.T) {
	for _, tc := range []struct {
		name, owner, visibility                             string
		private, exists, destPrivate, wantPrivate, wantPush bool
	}{
		{"private to account", "", "source", true, false, true, true, true},
		{"private to named account", "ALICE", "source", true, false, true, true, true},
		{"private to org", "vault", "source", true, false, true, true, true},
		{"force private to org", "vault", "private", false, false, true, true, true},
		{"public to org", "vault", "source", false, false, false, false, true},
		{"existing public blocked", "vault", "source", true, true, false, true, false},
		{"server ignored private flag", "vault", "source", true, false, false, true, false},
		{"existing private", "vault", "source", true, true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner, create := "alice", "/git/api/v1/user/repos"
			if tc.owner == "vault" {
				owner, create = "vault", "/git/api/v1/orgs/vault/repos"
			}
			var creates atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "token target-secret" || r.UserAgent() != version.UserAgent {
					t.Error("missing API headers")
				}
				w.Header().Set("Content-Type", "application/json")
				repo := map[string]any{"name": "example", "owner": map[string]string{"login": owner}, "private": tc.destPrivate, "clone_url": "http://" + r.Host + "/git/" + owner + "/example.git"}
				switch {
				case r.Method == "GET" && r.URL.Path == "/git/api/v1/user":
					_ = json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
				case r.Method == "GET" && r.URL.Path == "/git/api/v1/repos/"+owner+"/example":
					if !tc.exists {
						w.WriteHeader(404)
						return
					}
					_ = json.NewEncoder(w).Encode(repo)
				case r.Method == "POST" && r.URL.Path == create:
					creates.Add(1)
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["private"] != tc.wantPrivate || body["auto_init"] != false || body["name"] != "example" || body["default_branch"] != "main" {
						t.Errorf("create payload: %+v %v", body, err)
					}
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(repo)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			var pushes int
			dest, err := New(Options{BaseURL: srv.URL + "/git", Token: "target-secret", Owner: tc.owner, Visibility: tc.visibility}, pushFunc(func(_ context.Context, dir, remote string, creds source.Credentials) error {
				pushes++
				if !strings.HasSuffix(dir, "repos/github.com/alice/example.git") || remote != srv.URL+"/git/"+owner+"/example.git" || creds.Username != "alice" || creds.Token != "target-secret" {
					t.Error("unexpected Git target arguments")
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			batch := target.Batch{DataDir: t.TempDir(), Repositories: []target.Repository{{LocalPath: "github.com/alice/example.git", Repository: source.Repository{ID: "123", Name: "example", Private: tc.private, DefaultBranch: "main"}}}}
			n, err := dest.Sync(context.Background(), batch)
			if (err == nil) != tc.wantPush || (pushes == 1) != tc.wantPush || n != pushes || (creates.Load() == 0) != tc.exists {
				t.Fatalf("sync count=%d pushes=%d creates=%d: %v", n, pushes, creates.Load(), err)
			}
		})
	}
}
