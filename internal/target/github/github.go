package github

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
	ID, Token, Owner, Visibility, APIBaseURL, WebBaseURL string
	Timeout                                              time.Duration
}
type Target struct {
	opts     Options
	git      Git
	client   *http.Client
	api, web *url.URL
}
type user struct {
	Login string `json:"login"`
}
type repoInfo struct {
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
	CloneURL string `json:"clone_url"`
	Owner    user   `json:"owner"`
}

func New(o Options, git Git) (*Target, error) {
	if o.APIBaseURL == "" {
		o.APIBaseURL = "https://api.github.com"
	}
	if o.WebBaseURL == "" {
		o.WebBaseURL = "https://github.com"
	}
	api, err := source.CleanURL(o.APIBaseURL)
	if err != nil {
		return nil, err
	}
	web, err := source.CleanURL(o.WebBaseURL)
	if err != nil {
		return nil, err
	}
	if o.Visibility == "" {
		o.Visibility = "source"
	}
	if o.Visibility != "source" && o.Visibility != "private" {
		return nil, errors.New("invalid GitHub visibility")
	}
	if o.Owner != "" && !source.ValidSegment(o.Owner) {
		return nil, errors.New("invalid GitHub target owner")
	}
	if o.Timeout <= 0 {
		o.Timeout = 15 * time.Minute
	}
	return &Target{opts: o, git: git, api: api, web: web, client: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (t *Target) ID() string { return t.opts.ID }
func (t *Target) request(ctx context.Context, method, endpoint string, body, dst any) error {
	u := t.api.JoinPath(strings.TrimPrefix(endpoint, "/"))
	var rd io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return errors.New("encode GitHub request")
		}
		rd = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if e != nil {
		return errors.New("invalid GitHub request")
	}
	req.Header.Set("Authorization", "Bearer "+t.opts.Token)
	req.Header.Set("User-Agent", version.UserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := t.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("GitHub API network request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return &source.HTTPError{Operation: "GitHub API", Status: resp.StatusCode, RateLimited: source.IsRateLimit(resp.StatusCode, resp.Header, string(raw))}
	}
	if dst != nil {
		d := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
		if e := d.Decode(dst); e != nil {
			return errors.New("invalid GitHub API response")
		}
	}
	return nil
}
func (t *Target) Probe(ctx context.Context) (target.ProbeResult, error) {
	var u user
	if err := t.request(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return target.ProbeResult{}, err
	}
	if !source.ValidSegment(u.Login) {
		return target.ProbeResult{}, errors.New("GitHub API did not return an authenticated user")
	}
	if t.opts.Owner != "" && !strings.EqualFold(t.opts.Owner, u.Login) {
		var org user
		if err := t.request(ctx, http.MethodGet, "/orgs/"+url.PathEscape(t.opts.Owner), nil, &org); err != nil {
			return target.ProbeResult{}, err
		}
	}
	return target.ProbeResult{OK: true, Account: u.Login, Message: "GitHub connection successful"}, nil
}
func (t *Target) Sync(ctx context.Context, b target.Batch) (int, error) {
	if len(b.Repositories) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, t.opts.Timeout)
	defer cancel()
	var u user
	if e := t.request(ctx, http.MethodGet, "/user", nil, &u); e != nil {
		return 0, e
	}
	if !source.ValidSegment(u.Login) {
		return 0, errors.New("GitHub API did not return an authenticated user")
	}
	owner := u.Login
	if t.opts.Owner != "" {
		owner = t.opts.Owner
	}
	seen := map[string]bool{}
	for _, r := range b.Repositories {
		if !source.ValidSegment(r.Name) {
			return 0, errors.New("invalid GitHub target repository name")
		}
		n := strings.ToLower(r.Name)
		if seen[n] {
			return 0, errors.New("multiple routed repositories map to the same GitHub target name")
		}
		seen[n] = true
		if t.matches(r.CloneURL, owner, r.Name) {
			return 0, errors.New("GitHub target would push a repository back to itself")
		}
	}
	creds := source.Credentials{Username: "x-access-token", Token: t.opts.Token}
	count := 0
	var failures error
	for _, r := range b.Repositories {
		if ctx.Err() != nil {
			return count, errors.Join(failures, ctx.Err())
		}
		private := r.Private || t.opts.Visibility == "private"
		ep := "/repos/" + owner + "/" + r.Name
		var dest repoInfo
		e := t.request(ctx, http.MethodGet, ep, nil, &dest)
		if status(e, 404) {
			create := "/user/repos"
			if !strings.EqualFold(owner, u.Login) {
				create = "/orgs/" + owner + "/repos"
			}
			e = t.request(ctx, http.MethodPost, create, map[string]any{"name": r.Name, "private": private, "description": r.Description, "default_branch": r.DefaultBranch}, &dest)
		}
		if e == nil && private && !dest.Private {
			e = errors.New("destination must be confirmed private before pushing a private backup")
		}
		if e == nil && !strings.EqualFold(dest.Name, r.Name) {
			e = errors.New("GitHub API returned an unexpected repository")
		}
		if e == nil && dest.Owner.Login != "" && !strings.EqualFold(dest.Owner.Login, owner) {
			e = errors.New("GitHub API returned an unexpected repository owner")
		}
		if e == nil {
			e = t.git.Push(ctx, filepath.Join(b.DataDir, "repos", filepath.FromSlash(r.LocalPath)), t.web.JoinPath(owner, r.Name+".git").String(), creds)
		}
		if e != nil {
			failures = errors.Join(failures, fmt.Errorf("GitHub repository %s: %w", r.ID, e))
			var he *source.HTTPError
			if errors.As(e, &he) && (he.Status == 401 || he.Status == 403 || he.RateLimited) {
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
	want := t.web.JoinPath(owner, name+".git")
	return strings.EqualFold(u.Host, want.Host) && strings.EqualFold(strings.TrimSuffix(u.Path, ".git"), strings.TrimSuffix(want.Path, ".git"))
}
func status(err error, n int) bool {
	var h *source.HTTPError
	return errors.As(err, &h) && h.Status == n
}
