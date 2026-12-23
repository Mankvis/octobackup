package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/version"
)

func TestPaginationAndFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/user/repos" || r.URL.Query().Get("affiliation") != "owner,collaborator" || r.URL.Query().Get("per_page") != "100" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected discovery request: %s %s", r.Method, r.URL)
		}
		repo := func(id int, name string) map[string]any {
			return map[string]any{"id": id, "owner": map[string]any{"login": "alice"}, "name": name, "clone_url": "http://" + r.Host + "/alice/" + name + ".git", "private": true, "license": map[string]string{"spdx_id": "MIT"}, "size": 0}
		}
		stored := repo(1, "private")
		fork := repo(2, "fork")
		fork["fork"], fork["parent"] = true, map[string]string{"full_name": "upstream/project"}
		archived := repo(3, "archived")
		archived["archived"] = true
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", fmt.Sprintf(`<http://%s/user/repos?page=2>; rel="next"`, r.Host))
			_ = json.NewEncoder(w).Encode([]any{stored, archived})
		case "2":
			_ = json.NewEncoder(w).Encode([]any{fork})
		default:
			t.Error("unknown page")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	for _, includeForks := range []bool{true, false} {
		s, err := New(Options{ID: "fixture", Token: "fixture", BaseURL: srv.URL, Affiliation: "owner,collaborator", IncludeForks: includeForks})
		if err != nil {
			t.Fatal(err)
		}
		repos, err := s.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		expect := 1
		if includeForks {
			expect++
		}
		if len(repos) != expect || !repos[0].Private || repos[0].License != "MIT" || repos[0].ID != "1" {
			t.Fatalf("unexpected repositories: %+v", repos)
		}
		if includeForks && repos[1].ForkSource != "upstream/project" {
			t.Fatal(repos[1])
		}
	}
}

func TestDownloadArchiveRedirectDoesNotForwardToken(t *testing.T) {
	var archiveRequested atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/repos/alice/project/tarball/feature%2Ftopic":
			if r.Header.Get("Authorization") != "Bearer private-pat" {
				t.Errorf("API request authorization = %q", r.Header.Get("Authorization"))
			}
			http.Redirect(w, r, "/archive?token=signed-secret", http.StatusFound)
		case "/archive":
			archiveRequested.Store(true)
			if r.Header.Get("Authorization") != "" {
				t.Errorf("redirect request forwarded Authorization: %q", r.Header.Get("Authorization"))
			}
			if r.Header.Get("User-Agent") != version.UserAgent {
				t.Errorf("redirect request User-Agent = %q", r.Header.Get("User-Agent"))
			}
			_, _ = io.WriteString(w, "archive-data")
		default:
			t.Errorf("unexpected archive request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s, err := New(Options{Token: "private-pat", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	err = s.DownloadArchive(context.Background(), source.Repository{Owner: "alice", Name: "project", DefaultBranch: "feature/topic"}, &output)
	if err != nil || output.String() != "archive-data" || !archiveRequested.Load() {
		t.Fatalf("download: body=%q requested=%v err=%v", output.String(), archiveRequested.Load(), err)
	}
}

func TestDownloadArchiveRejectsUntrustedRedirectAndRedactsSignedURL(t *testing.T) {
	for _, test := range []struct {
		name     string
		location string
		status   int
	}{
		{name: "untrusted host", location: "https://attacker.example/archive?token=signed-secret", status: http.StatusFound},
		{name: "signed error response", location: "/archive?token=signed-secret", status: http.StatusFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			var redirected atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/archive" {
					redirected.Store(true)
					http.Error(w, "fixture error", http.StatusForbidden)
					return
				}
				w.Header().Set("Location", test.location)
				w.WriteHeader(test.status)
			}))
			defer srv.Close()
			s, err := New(Options{Token: "private-pat", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			err = s.DownloadArchive(context.Background(), source.Repository{Owner: "alice", Name: "project", DefaultBranch: "main"}, io.Discard)
			if err == nil || strings.Contains(err.Error(), "signed-secret") || strings.Contains(err.Error(), "attacker.example") {
				t.Fatalf("unsafe redirect error: %v", err)
			}
			if test.name == "untrusted host" && redirected.Load() {
				t.Fatal("untrusted redirect was followed")
			}
			if test.name == "signed error response" && !redirected.Load() {
				t.Fatal("trusted same-host redirect was not followed")
			}
		})
	}
}

func TestDownloadArchiveStreamsDirectResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/repos/alice/project/tarball" {
			t.Errorf("unexpected direct archive request: %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = io.WriteString(w, "direct archive")
	}))
	defer srv.Close()
	s, err := New(Options{Token: "fixture", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	if err := s.DownloadArchive(context.Background(), source.Repository{Owner: "alice", Name: "project"}, &output); err != nil || output.String() != "direct archive" {
		t.Fatalf("direct response: %q, %v", output.String(), err)
	}
}

func TestDiscoveryHTTPErrorClassification(t *testing.T) {
	for _, test := range []struct {
		code    int
		headers map[string]string
		message string
		limited bool
		wait    time.Duration
	}{
		{401, nil, "bad credentials", false, 0},
		{403, nil, "account suspended", false, 0},
		{403, map[string]string{"Retry-After": "10"}, "slow down", true, 10 * time.Second},
		{403, nil, "secondary rate limit", true, 0},
		{403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": fmt.Sprint(time.Now().Add(time.Minute).Unix())}, "primary rate limit", true, 59 * time.Second},
		{429, map[string]string{"Retry-After": "12"}, "limited", true, 12 * time.Second},
	} {
		t.Run(fmt.Sprintf("%d %s", test.code, test.message), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for key, value := range test.headers {
					w.Header().Set(key, value)
				}
				w.WriteHeader(test.code)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": test.message + " DO_NOT_ECHO"})
			}))
			defer srv.Close()
			client, err := New(Options{BaseURL: srv.URL, Token: "DO_NOT_ECHO"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.List(context.Background())
			var httpErr *source.HTTPError
			if !errors.As(err, &httpErr) || httpErr.Status != test.code || httpErr.RateLimited != test.limited || httpErr.RetryAfter+time.Second < test.wait || strings.Contains(err.Error(), "DO_NOT_ECHO") {
				t.Fatalf("unexpected error: %+v", err)
			}
		})
	}
}

func TestOrganizationAndAccountPagination(t *testing.T) {
	var badOrg atomic.Bool
	repo := func(r *http.Request, id int, owner, name string) map[string]any {
		return map[string]any{"id": id, "name": name, "owner": map[string]string{"login": owner},
			"clone_url": "http://" + r.Host + "/" + owner + "/" + name + ".git", "has_wiki": true}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != version.UserAgent || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing client headers")
		}
		w.Header().Set("Content-Type", "application/json")
		page := r.URL.Query().Get("page")
		next := func() { w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?page=2>; rel="next"`, r.Host, r.URL.Path)) }
		var output any
		switch r.URL.Path {
		case "/user/repos":
			output = []any{repo(r, 1, "alice", "good"), repo(r, 2, "eng", "archived-draft"), repo(r, 4, "backups", "private")}
		case "/orgs/eng/repos":
			if badOrg.Load() {
				http.Error(w, "DO_NOT_ECHO", 404)
				return
			}
			if r.URL.Query().Get("type") != "all" {
				t.Error("org discovery must request all repository types")
			}
			if page == "1" {
				next()
				output = []any{repo(r, 2, "eng", "archived-draft")}
			} else {
				output = []any{repo(r, 3, "eng", "good")}
			}
		case "/gists":
			if page == "1" {
				next()
			}
			output = []any{map[string]any{"id": "gist" + page, "git_pull_url": "http://" + r.Host + "/gist" + page + ".git", "public": false}}
		case "/user/starred":
			if page == "1" {
				next()
			}
			if !strings.Contains(r.Header.Get("Accept"), "star") {
				t.Error("missing star timestamp media type")
			}
			output = []any{map[string]any{"repo": map[string]string{"full_name": "alice/repo" + page, "html_url": "https://github.com/alice/repo" + page}, "starred_at": "2026-01-01T01:02:03Z"}}
		default:
			t.Errorf("unexpected API request %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(output)
	}))
	defer srv.Close()
	s, err := New(Options{ID: "fixture", Token: "fixture", BaseURL: srv.URL, Orgs: []string{"eng", "backups"},
		Include: []string{"good", "eng/*"}, Exclude: []string{"*-draft"}, ExcludeOrgs: []string{"BACKUPS"}, IncludeForks: true, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inv, err := s.Inventory(ctx)
	if err != nil || len(inv.All) != 4 || len(inv.Selected) != 2 || inv.Selected[1].ID != "3" || !inv.Selected[1].HasWiki {
		t.Fatalf("inventory: %+v, %v", inv, err)
	}
	gists, err := s.Gists(ctx)
	if err != nil || len(gists) != 2 || gists[1].Public || gists[1].ID != "gist2" {
		t.Fatalf("gists: %+v, %v", gists, err)
	}
	stars, err := s.Starred(ctx)
	if err != nil || len(stars) != 2 || stars[1].FullName != "alice/repo2" || stars[1].StarredAt.IsZero() {
		t.Fatalf("stars: %+v, %v", stars, err)
	}
	badOrg.Store(true)
	_, err = s.List(ctx)
	var org *source.OrgNotFound
	if !errors.As(err, &org) || org.Name != "eng" || strings.Contains(err.Error(), "DO_NOT_ECHO") {
		t.Fatalf("org 404: %v", err)
	}
}
