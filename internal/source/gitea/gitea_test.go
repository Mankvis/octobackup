package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/version"
)

func TestForgeSourcePaginationFiltersAndBreakers(t *testing.T) {
	var orgStatus atomic.Int32
	var redirectCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token TEST_SECRET" || r.UserAgent() != version.UserAgent || r.URL.Query().Get("limit") != "50" {
			t.Errorf("unexpected API request: %s", r.URL)
		}
		repo := func(id int, owner, name string, fork, archived bool) map[string]any {
			return map[string]any{"id": id, "name": name, "owner": map[string]string{"login": owner}, "clone_url": "http://" + r.Host + "/forge/" + owner + "/" + name + ".git",
				"private": true, "fork": fork, "archived": archived, "has_wiki": true, "updated_at": "2026-05-04T11:00:00Z"}
		}
		var output []map[string]any
		switch r.URL.Path {
		case "/forge/api/v1/user/repos":
			switch r.URL.Query().Get("page") {
			case "1":
				w.Header().Set("Link", `<https://other.example/api/v1/user/repos?page=2>; rel="next"`)
				output = append(output, repo(1, "alice", "main", false, false))
			case "2":
				output = append(output, repo(2, "alice", "fork", true, false), repo(3, "backup", "copy", false, false))
			default:
				t.Error("unexpected page")
			}
		case "/forge/api/v1/orgs/team/repos":
			if code := orgStatus.Load(); code != 0 {
				w.Header().Set("Retry-After", "3")
				w.Header().Set("Location", "/other")
				http.Error(w, "TEST_SECRET", int(code))
				return
			}
			output = append(output, repo(1, "alice", "main", false, false), repo(4, "team", "rules", false, false), repo(5, "team", "archived", false, true))
		case "/other":
			redirectCalls.Add(1)
			return
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(output)
	}))
	defer srv.Close()
	client, err := New(Options{ID: "forge", Token: "TEST_SECRET", BaseURL: srv.URL + "/forge", Orgs: []string{"team", "backup"},
		Filter: source.Filter{Include: []string{"main", "team/*"}, ExcludeOrgs: []string{"Backup"}}})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := client.Inventory(context.Background())
	if err != nil || len(inv.All) != 5 || len(inv.Selected) != 2 || inv.Selected[1].FullName != "team/rules" || !inv.Selected[1].HasWiki || !inv.Selected[1].Private || inv.Selected[1].PushedAt.IsZero() {
		t.Fatalf("inventory: %+v %v", inv, err)
	}
	for _, status := range []int32{404, 429, 403, 307} {
		orgStatus.Store(status)
		_, err := client.List(context.Background())
		if err == nil || strings.Contains(err.Error(), "TEST_SECRET") {
			t.Fatalf("error %d: %v", status, err)
		}
		var org *source.OrgNotFound
		var httpErr *source.HTTPError
		if status == 404 {
			if !errors.As(err, &org) || org.Name != "team" {
				t.Fatal(err)
			}
		} else if !errors.As(err, &httpErr) || fmt.Sprint(httpErr.Status) != fmt.Sprint(status) || ((status == 429 || status == 403) && (!httpErr.RateLimited || httpErr.RetryAfter != 3*time.Second)) {
			t.Fatal(err)
		}
	}
	if redirectCalls.Load() != 0 {
		t.Fatal("API redirect followed")
	}
}
