package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeResolvesNestedNamespace(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("PRIVATE-TOKEN") != "pat" {
			t.Errorf("missing token")
		}
		switch r.URL.Path {
		case "/api/v4/user":
			_ = json.NewEncoder(w).Encode(map[string]string{"username": "alice"})
		case "/api/v4/namespaces/team/sub":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4, "full_path": "team/sub"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d, e := New(Options{ID: "gl", BaseURL: srv.URL, Token: "pat", Owner: "team/sub"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	got, e := d.Probe(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if !got.OK || got.Account != "alice" || calls != 2 {
		t.Fatalf("result=%+v calls=%d", got, calls)
	}
}
