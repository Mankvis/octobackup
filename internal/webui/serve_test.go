package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAvailableAndHandler(t *testing.T) {
	if Available(nil) {
		t.Fatal("nil FS should not be available")
	}
	if Available(fstest.MapFS{}) {
		t.Fatal("empty FS without index.html should not be available")
	}
	fsys := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>app</body></html>")},
		"assets/app-abc123.js": {Data: []byte("console.log('ok');")},
		"favicon.svg":          {Data: []byte("<svg></svg>")},
	}
	if !Available(fsys) {
		t.Fatal("expected FS with index.html to be available")
	}
	handler := NewHandler(fsys)

	// SPA route returns index.html with no-store and strict CSP.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/repos", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<body>app</body>") {
		t.Fatalf("SPA fallback: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("headers: %+v", w.Header())
	}

	// Hashed asset gets immutable cache header.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %+v", w.Code, w.Header())
	}

	// Missing asset with extension returns 404, not index.html.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d", w.Code)
	}

	// Non-GET/HEAD returns 405 Method Not Allowed.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/repos", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to SPA: %d", w.Code)
	}

	// HEAD on SPA route succeeds with empty body.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/logs", nil))
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("HEAD SPA: %d len=%d", w.Code, w.Body.Len())
	}
}
