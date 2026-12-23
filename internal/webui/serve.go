// Package webui serves the embedded single-page dashboard with strict security headers.
package webui

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const cspHeader = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

// Available reports whether fsys contains a non-empty built index.html.
func Available(fsys fs.FS) bool {
	if fsys == nil {
		return false
	}
	info, err := fs.Stat(fsys, "index.html")
	return err == nil && !info.IsDir()
}

// NewHandler serves static frontend assets and SPA fallback routes from fsys.
func NewHandler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		setSecurityHeaders(w)
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if !Available(fsys) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, req)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+req.URL.Path), "/")
		if clean == "" || clean == "." {
			serveFile(w, req, fsys, "index.html", "no-store")
			return
		}
		if info, err := fs.Stat(fsys, clean); err == nil && !info.IsDir() {
			cache := "public, max-age=3600"
			switch {
			case clean == "index.html":
				cache = "no-store"
			case strings.HasPrefix(clean, "assets/"):
				cache = "public, max-age=31536000, immutable"
			}
			serveFile(w, req, fsys, clean, cache)
			return
		}
		if path.Ext(clean) != "" {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, req)
			return
		}
		serveFile(w, req, fsys, "index.html", "no-store")
	})
}

func serveFile(w http.ResponseWriter, req *http.Request, fsys fs.FS, name, cacheControl string) {
	f, err := fsys.Open(name)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, req)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Cache-Control", cacheControl)
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, req, info.Name(), info.ModTime(), rs)
		return
	}
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, req, info.Name(), info.ModTime(), bytes.NewReader(data))
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", cspHeader)
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}
