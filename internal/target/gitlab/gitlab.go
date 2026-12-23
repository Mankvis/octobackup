package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target"
	"github.com/Mankvis/octobackup/internal/version"
)

type Git interface {
	Push(context.Context, string, string, source.Credentials) error
}
type Options struct {
	ID, BaseURL, Token, Owner, Visibility string
	Timeout                               time.Duration
}
type Target struct {
	o    Options
	git  Git
	base *url.URL
	http *http.Client
}
type account struct {
	Username string `json:"username"`
}
type project struct {
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
	Visibility        string `json:"visibility"`
	HTTPURL           string `json:"http_url_to_repo"`
	Namespace         struct {
		Path string `json:"path"`
	} `json:"namespace"`
}

func New(o Options, g Git) (*Target, error) {
	if o.BaseURL == "" {
		o.BaseURL = "https://gitlab.com"
	}
	u, e := source.CleanURL(o.BaseURL)
	if e != nil {
		return nil, e
	}
	if o.Visibility == "" {
		o.Visibility = "source"
	}
	if o.Visibility != "source" && o.Visibility != "private" {
		return nil, errors.New("invalid GitLab visibility")
	}
	if o.Timeout <= 0 {
		o.Timeout = 15 * time.Minute
	}
	return &Target{o: o, git: g, base: u, http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (t *Target) ID() string { return t.o.ID }
func (t *Target) request(ctx context.Context, m, ep string, body, dst any) error {
	u := t.base.JoinPath("api/v4", strings.TrimPrefix(ep, "/"))
	var rd io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return errors.New("encode GitLab request")
		}
		rd = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, m, u.String(), rd)
	if e != nil {
		return errors.New("invalid GitLab request")
	}
	req.Header.Set("PRIVATE-TOKEN", t.o.Token)
	req.Header.Set("User-Agent", version.UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := t.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("GitLab API network request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return &source.HTTPError{Operation: "GitLab API", Status: resp.StatusCode, RateLimited: source.IsRateLimit(resp.StatusCode, resp.Header, string(raw))}
	}
	if dst != nil {
		d := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
		if e := d.Decode(dst); e != nil {
			return errors.New("invalid GitLab API response")
		}
	}
	return nil
}
func (t *Target) namespace(ctx context.Context, username string) (string, int64, error) {
	if t.o.Owner == "" || strings.EqualFold(t.o.Owner, username) {
		return username, 0, nil
	}
	var ns struct {
		ID       int64  `json:"id"`
		FullPath string `json:"full_path"`
	}
	if e := t.request(ctx, http.MethodGet, "namespaces/"+url.PathEscape(t.o.Owner), nil, &ns); e != nil {
		return "", 0, e
	}
	if ns.ID == 0 {
		return "", 0, errors.New("GitLab API returned an invalid namespace")
	}
	return ns.FullPath, ns.ID, nil
}
func (t *Target) Probe(ctx context.Context) (target.ProbeResult, error) {
	var u account
	if e := t.request(ctx, http.MethodGet, "user", nil, &u); e != nil {
		return target.ProbeResult{}, e
	}
	if !source.ValidSegment(u.Username) {
		return target.ProbeResult{}, errors.New("GitLab API did not return an authenticated user")
	}
	ns, _, e := t.namespace(ctx, u.Username)
	if e != nil {
		return target.ProbeResult{}, e
	}
	return target.ProbeResult{OK: true, Account: u.Username, Message: "GitLab connection successful; namespace " + ns}, nil
}
func (t *Target) Sync(ctx context.Context, b target.Batch) (int, error) {
	if len(b.Repositories) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, t.o.Timeout)
	defer cancel()
	var user account
	if e := t.request(ctx, http.MethodGet, "user", nil, &user); e != nil {
		return 0, e
	}
	if !source.ValidSegment(user.Username) {
		return 0, errors.New("GitLab API did not return an authenticated user")
	}
	ns, nid, e := t.namespace(ctx, user.Username)
	if e != nil {
		return 0, e
	}
	seen := map[string]bool{}
	for _, r := range b.Repositories {
		if !source.ValidSegment(r.Name) {
			return 0, errors.New("invalid GitLab target repository name")
		}
		k := strings.ToLower(r.Name)
		if seen[k] {
			return 0, errors.New("multiple routed repositories map to the same GitLab target name")
		}
		seen[k] = true
		if t.matches(r.CloneURL, ns, r.Name) {
			return 0, errors.New("GitLab target would push a repository back to itself")
		}
	}
	count := 0
	var failures error
	for _, r := range b.Repositories {
		private := r.Private || t.o.Visibility == "private"
		full := ns + "/" + r.Name
		var p project
		e := t.request(ctx, http.MethodGet, "projects/"+url.PathEscape(full), nil, &p)
		if st(e, 404) {
			body := map[string]any{"name": r.Name, "path": r.Name, "visibility": "public", "description": r.Description, "default_branch": r.DefaultBranch}
			if private {
				body["visibility"] = "private"
			}
			if nid != 0 {
				body["namespace_id"] = nid
			}
			e = t.request(ctx, http.MethodPost, "projects", body, &p)
		}
		if e == nil && private && p.Visibility != "private" {
			e = errors.New("destination must be confirmed private before pushing a private backup")
		}
		if e == nil && !strings.EqualFold(p.Path, r.Name) {
			e = errors.New("GitLab API returned an unexpected project")
		}
		if e == nil && !strings.EqualFold(p.PathWithNamespace, full) {
			e = errors.New("GitLab API returned an unexpected project namespace")
		}
		clone := p.HTTPURL
		if clone == "" {
			clone = t.base.JoinPath(ns, r.Name+".git").String()
		}
		if e == nil {
			e = t.git.Push(ctx, filepath.Join(b.DataDir, "repos", filepath.FromSlash(r.LocalPath)), clone, source.Credentials{Username: "oauth2", Token: t.o.Token})
		}
		if e != nil {
			failures = errors.Join(failures, fmt.Errorf("GitLab repository %s: %w", r.ID, e))
			var h *source.HTTPError
			if errors.As(e, &h) && (h.Status == 401 || h.Status == 403 || h.RateLimited) {
				break
			}
		} else {
			count++
		}
	}
	return count, failures
}
func (t *Target) matches(raw, owner, name string) bool {
	u, e := source.CleanURL(raw)
	if e != nil {
		return false
	}
	basePath := strings.TrimSuffix(t.base.Path, "/")
	return strings.EqualFold(u.Host, t.base.Host) && strings.EqualFold(strings.TrimSuffix(u.Path, ".git"), strings.TrimSuffix(basePath+"/"+owner+"/"+name, ".git"))
}
func st(e error, n int) bool { var h *source.HTTPError; return errors.As(e, &h) && h.Status == n }
