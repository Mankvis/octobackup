// Package github discovers repositories through the authenticated GitHub REST API.
package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	gh "github.com/google/go-github/v83/github"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/version"
)

type Options struct {
	ID                            string
	Token                         string
	Affiliation                   string
	IncludeForks                  bool
	IncludeArchived               bool
	Orgs                          []string
	Include, Exclude, ExcludeOrgs []string
	BaseURL                       string // Override for a local API fixture or a compatible endpoint.
}

type Source struct {
	opts        Options
	client      *gh.Client
	cloneHost   string
	cloneScheme string
}

func New(opts Options) (*Source, error) {
	// Reject redirects so a PAT is never sent to a server introduced by a redirect.
	client := gh.NewClient(&http.Client{Transport: http.DefaultTransport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).WithAuthToken(opts.Token)
	client.UserAgent = version.UserAgent
	host, scheme := "github.com", "https"
	if opts.BaseURL != "" {
		u, err := source.CleanURL(opts.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("GitHub BaseURL: %w", err)
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/"
		client.BaseURL = u
		host, scheme = u.Host, u.Scheme
	}
	if opts.Affiliation == "" {
		opts.Affiliation = "owner"
	}
	return &Source{opts: opts, client: client, cloneHost: host, cloneScheme: scheme}, nil
}

func (s *Source) ID() string { return s.opts.ID }
func (s *Source) Credentials() source.Credentials {
	return source.Credentials{Username: "x-access-token", Token: s.opts.Token}
}

const maxArchiveBytes int64 = 512 << 20

// DownloadArchive streams a repository tarball without forwarding the API token to a redirect target.
func (s *Source) DownloadArchive(ctx context.Context, repo source.Repository, dst io.Writer) error {
	if !source.ValidSegment(repo.Owner) || !source.ValidSegment(repo.Name) {
		return errors.New("download GitHub repository archive: invalid repository identity")
	}
	endpoint := "repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/tarball"
	if repo.DefaultBranch != "" {
		endpoint += "/" + url.PathEscape(repo.DefaultBranch)
	}
	request, err := s.client.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("download GitHub repository archive: could not create API request")
	}
	var archiveTransport http.RoundTripper = http.DefaultTransport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := base.Clone()
		cloned.ResponseHeaderTimeout = 30 * time.Second
		defer cloned.CloseIdleConnections()
		archiveTransport = cloned
	}
	apiArchiveClient := &http.Client{
		Transport:     s.client.Client().Transport,
		Timeout:       0,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := apiArchiveClient.Do(request.WithContext(ctx))
	if err != nil {
		return errors.New("download GitHub repository archive: API request failed")
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusOK {
		return copyArchive(dst, response.Body)
	}
	if !isArchiveRedirect(response.StatusCode) || response.Header.Get("Location") == "" {
		return fmt.Errorf("download GitHub repository archive: HTTP %d", response.StatusCode)
	}
	redirect, err := request.URL.Parse(response.Header.Get("Location"))
	if err != nil || !s.validArchiveRedirect(redirect) {
		return errors.New("download GitHub repository archive: rejected redirect target")
	}

	redirectRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, redirect.String(), nil)
	if err != nil {
		return errors.New("download GitHub repository archive: invalid redirect target")
	}
	redirectRequest.Header.Set("User-Agent", version.UserAgent)
	redirectClient := &http.Client{
		Transport: archiveTransport,
		Timeout:   0,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) == 0 || !sameURLHost(next.URL, via[0].URL) {
				return http.ErrUseLastResponse
			}
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			next.Header.Del("Authorization")
			next.Header.Set("User-Agent", version.UserAgent)
			return nil
		},
	}
	redirectResponse, err := redirectClient.Do(redirectRequest)
	if err != nil {
		return errors.New("download GitHub repository archive: redirect request failed")
	}
	defer redirectResponse.Body.Close()
	if redirectResponse.StatusCode != http.StatusOK {
		return fmt.Errorf("download GitHub repository archive: redirect returned HTTP %d", redirectResponse.StatusCode)
	}
	return copyArchive(dst, redirectResponse.Body)
}

func (s *Source) validArchiveRedirect(target *url.URL) bool {
	if target == nil || target.User != nil || target.Host == "" || target.Fragment != "" {
		return false
	}
	if s.opts.BaseURL != "" {
		return strings.EqualFold(target.Scheme, s.client.BaseURL.Scheme) && strings.EqualFold(target.Host, s.client.BaseURL.Host)
	}
	if !strings.EqualFold(target.Scheme, "https") {
		return false
	}
	switch strings.ToLower(target.Hostname()) {
	case "codeload.github.com", "api.github.com", "github.com":
		return target.Port() == "" || target.Port() == "443"
	default:
		return false
	}
}

func isArchiveRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func sameURLHost(a, b *url.URL) bool {
	return a != nil && b != nil && strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func copyArchive(dst io.Writer, src io.Reader) error {
	n, err := io.Copy(dst, io.LimitReader(src, maxArchiveBytes+1))
	if err != nil {
		return errors.New("download GitHub repository archive: transfer failed")
	}
	if n > maxArchiveBytes {
		return errors.New("download GitHub repository archive: archive exceeds size limit")
	}
	return nil
}

// CurrentUser returns best-effort authenticated account metadata (login, email, display name).
func (s *Source) CurrentUser(ctx context.Context) (username, email, name string, err error) {
	u, resp, err := s.client.Users.Get(ctx, "")
	if err != nil {
		return "", "", "", discoveryError(ctx, "GitHub user lookup", resp, err)
	}
	if u == nil {
		return "", "", "", nil
	}
	return strings.TrimSpace(u.GetLogin()), strings.TrimSpace(u.GetEmail()), strings.TrimSpace(u.GetName()), nil
}

func (s *Source) List(ctx context.Context) ([]source.Repository, error) {
	inv, err := s.Inventory(ctx)
	return inv.Selected, err
}

func (s *Source) Inventory(ctx context.Context) (source.Inventory, error) {
	filter := source.Filter{IncludeForks: s.opts.IncludeForks, IncludeArchived: s.opts.IncludeArchived,
		Include: s.opts.Include, Exclude: s.opts.Exclude, ExcludeOrgs: s.opts.ExcludeOrgs}
	list := func(opts gh.ListOptions) ([]*gh.Repository, *gh.Response, error) {
		return s.client.Repositories.ListByAuthenticatedUser(ctx, &gh.RepositoryListByAuthenticatedUserOptions{Affiliation: s.opts.Affiliation, ListOptions: opts})
	}
	entries, err := collect(ctx, "GitHub repository discovery", list)
	if err != nil {
		return source.Inventory{}, err
	}
	for _, org := range s.opts.Orgs {
		if filter.ExcludesOwner(org) {
			continue
		}
		if !source.ValidSegment(org) {
			return source.Inventory{}, errors.New("invalid GitHub organization")
		}
		page, err := collect(ctx, "GitHub organization repository discovery", func(opts gh.ListOptions) ([]*gh.Repository, *gh.Response, error) {
			return s.client.Repositories.ListByOrg(ctx, org, &gh.RepositoryListByOrgOptions{Type: "all", ListOptions: opts})
		})
		if err != nil {
			var httpErr *source.HTTPError
			if errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound {
				err = &source.OrgNotFound{Name: org}
			}
			return source.Inventory{}, err
		}
		entries = append(entries, page...)
	}
	seen := make(map[string]int)
	var repos []source.Repository
	for _, entry := range entries {
		repo, err := s.repository(entry)
		if err != nil {
			return source.Inventory{}, err
		}
		if i, ok := seen[repo.ID]; ok {
			repos[i].Private = repos[i].Private || repo.Private
			continue
		}
		seen[repo.ID] = len(repos)
		repos = append(repos, repo)
	}
	return filter.Apply(repos), nil
}

func collect[T any](ctx context.Context, operation string, fetch func(gh.ListOptions) ([]*T, *gh.Response, error)) ([]*T, error) {
	var entries []*T
	for opts := (gh.ListOptions{PerPage: 100, Page: 1}); ; {
		page, resp, err := fetch(opts)
		if err != nil {
			return nil, discoveryError(ctx, operation, resp, err)
		}
		for _, entry := range page {
			if entry == nil {
				return nil, fmt.Errorf("%s: null entry", operation)
			}
		}
		entries = append(entries, page...)
		if resp.NextPage == 0 {
			return entries, nil
		}
		if resp.NextPage <= opts.Page {
			return nil, fmt.Errorf("%s: repeated or invalid page", operation)
		}
		opts.Page = resp.NextPage
	}
}

func (s *Source) Gists(ctx context.Context) ([]source.Gist, error) {
	entries, err := collect(ctx, "GitHub gist discovery", func(opts gh.ListOptions) ([]*gh.Gist, *gh.Response, error) {
		return s.client.Gists.List(ctx, "", &gh.GistListOptions{ListOptions: opts})
	})
	if err != nil {
		return nil, err
	}
	host, scheme := "gist.github.com", "https"
	if s.opts.BaseURL != "" {
		host, scheme = s.cloneHost, s.cloneScheme
	}
	gists := make([]source.Gist, 0, len(entries))
	seen := make(map[string]bool)
	for _, entry := range entries {
		id := entry.GetID()
		u, err := source.CleanURL(entry.GetGitPullURL())
		if err != nil || !source.ValidSegment(id) || !strings.EqualFold(u.Host, host) || u.Scheme != scheme ||
			(u.Path != "/"+id+".git" && u.Path != "/"+id) || u.EscapedPath() != u.Path {
			return nil, errors.New("GitHub gist discovery: invalid gist identity or clone URL")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		gists = append(gists, source.Gist{ID: id, CloneURL: u.String(), URL: cleanAssetURL(entry.GetHTMLURL()),
			Description: entry.GetDescription(), Public: entry.GetPublic(), CreatedAt: entry.GetCreatedAt().Time, UpdatedAt: entry.GetUpdatedAt().Time})
	}
	return gists, nil
}

func (s *Source) Starred(ctx context.Context) ([]source.Star, error) {
	entries, err := collect(ctx, "GitHub starred discovery", func(opts gh.ListOptions) ([]*gh.StarredRepository, *gh.Response, error) {
		return s.client.Activity.ListStarred(ctx, "", &gh.ActivityListStarredOptions{ListOptions: opts})
	})
	if err != nil {
		return nil, err
	}
	stars := make([]source.Star, 0, len(entries))
	for _, entry := range entries {
		repo := entry.Repository
		if repo == nil {
			return nil, errors.New("GitHub starred discovery: missing repository")
		}
		var starredAt time.Time
		if entry.StarredAt != nil {
			starredAt = entry.StarredAt.Time
		}
		stars = append(stars, source.Star{FullName: repo.GetFullName(), URL: cleanAssetURL(repo.GetHTMLURL()),
			Description: repo.GetDescription(), StarredAt: starredAt})
	}
	return stars, nil
}

func cleanAssetURL(raw string) string {
	u, err := source.CleanURL(raw)
	if err == nil {
		return u.String()
	}
	return ""
}

func (s *Source) repository(r *gh.Repository) (source.Repository, error) {
	u, err := source.CleanURL(r.GetCloneURL())
	owner, name := r.GetOwner().GetLogin(), r.GetName()
	if err != nil || !strings.EqualFold(u.Host, s.cloneHost) || u.Scheme != s.cloneScheme || r.GetID() <= 0 || !source.ValidSegment(owner) || !source.ValidSegment(name) || !strings.EqualFold(u.Path, "/"+owner+"/"+name+".git") || path.Clean(u.Path) != u.Path || u.EscapedPath() != u.Path {
		return source.Repository{}, errors.New("GitHub repository listing contains an invalid repository identity or clone URL")
	}
	var forkSource string
	if r.GetFork() {
		forkSource = r.GetParent().GetFullName()
		if forkSource == "" {
			forkSource = r.GetSource().GetFullName()
		}
	}
	return source.Repository{
		ID: strconv.FormatInt(r.GetID(), 10), Host: strings.ToLower(u.Hostname()), Owner: owner, Name: name,
		FullName: owner + "/" + name, CloneURL: u.String(), DefaultBranch: r.GetDefaultBranch(),
		Description: r.GetDescription(), Topics: r.Topics, Homepage: r.GetHomepage(),
		Private: r.Private == nil || r.GetPrivate() || r.GetVisibility() == "internal" || r.GetVisibility() == "private", HasWiki: r.GetHasWiki(), Fork: r.GetFork(), Archived: r.GetArchived(),
		License: r.GetLicense().GetSPDXID(), ForkSource: forkSource, PushedAt: r.GetPushedAt().Time,
	}, nil
}

func discoveryError(ctx context.Context, operation string, response *gh.Response, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var primary *gh.RateLimitError
	var secondary *gh.AbuseRateLimitError
	var apiError *gh.ErrorResponse
	var raw *http.Response
	if response != nil {
		raw = response.Response
	}
	var message string
	var typedLimit bool
	switch {
	case errors.As(err, &primary):
		raw, typedLimit = primary.Response, true
	case errors.As(err, &secondary):
		raw, typedLimit = secondary.Response, true
	case errors.As(err, &apiError):
		raw, message = apiError.Response, apiError.Message
	}
	if raw != nil && raw.StatusCode >= 300 {
		limited := typedLimit || source.IsRateLimit(raw.StatusCode, raw.Header, message)
		e := &source.HTTPError{Operation: operation, Status: raw.StatusCode, RateLimited: limited}
		if limited {
			e.RetryAfter = source.RetryDelay(raw.Header, time.Now())
		}
		return e
	}
	// SDK errors may embed remote response bodies or request URLs.
	return fmt.Errorf("%s failed: network error or invalid API response", operation)
}
