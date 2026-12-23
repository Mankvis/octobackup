package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target"
)

func TestProbeAuthenticatedUserAndOrg(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer pat" || r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("unexpected auth headers")
		}
		switch r.URL.Path {
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
		case "/orgs/team":
			_ = json.NewEncoder(w).Encode(map[string]string{"login": "team"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d, err := New(Options{ID: "gh", Token: "pat", Owner: "team", APIBaseURL: srv.URL, WebBaseURL: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Account != "alice" || len(calls) != 2 {
		t.Fatalf("result=%+v calls=%v", got, calls)
	}
}

func TestPrivateGitHubRepoCannotBePublic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"alice"}`))
		case "/repos/alice/private":
			_, _ = w.Write([]byte(`{"name":"private","private":false}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d, _ := New(Options{ID: "gh", Token: "pat", APIBaseURL: srv.URL, WebBaseURL: srv.URL}, nil)
	_, err := d.Sync(context.Background(), target.Batch{Repositories: []target.Repository{{Repository: source.Repository{Name: "private", ID: "1", Private: true}}}})
	if err == nil {
		t.Fatal("expected private safety failure")
	}
}
