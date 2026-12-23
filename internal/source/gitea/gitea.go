// Package gitea discovers repositories on Gitea and Forgejo.
package gitea

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Mankvis/octobackup/internal/forgeapi"
	"github.com/Mankvis/octobackup/internal/source"
)

type Options struct {
	ID, BaseURL, Token string
	Orgs               []string
	Filter             source.Filter
}

type Source struct {
	opts Options
	api  *forgeapi.Client
}

func New(opts Options) (*Source, error) {
	api, err := forgeapi.New(opts.BaseURL, opts.Token)
	if err != nil {
		return nil, err
	}
	return &Source{opts: opts, api: api}, nil
}

func (s *Source) ID() string { return s.opts.ID }
func (s *Source) Credentials() source.Credentials {
	// Gitea and Forgejo accept a PAT in the Basic password field for Git HTTP.
	return source.Credentials{Username: "x-access-token", Token: s.opts.Token}
}

// CurrentUser returns best-effort authenticated account metadata (username, email, full name).
func (s *Source) CurrentUser(ctx context.Context) (username, email, name string, err error) {
	var u struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		Email    string `json:"email"`
		FullName string `json:"full_name"`
	}
	if _, err := s.api.Do(ctx, http.MethodGet, "user", nil, nil, &u); err != nil {
		return "", "", "", err
	}
	login := strings.TrimSpace(u.Login)
	if login == "" {
		login = strings.TrimSpace(u.Username)
	}
	return login, strings.TrimSpace(u.Email), strings.TrimSpace(u.FullName), nil
}

func (s *Source) List(ctx context.Context) ([]source.Repository, error) {
	inv, err := s.Inventory(ctx)
	return inv.Selected, err
}

func (s *Source) Inventory(ctx context.Context) (source.Inventory, error) {
	entries, err := s.list(ctx, "user/repos")
	if err != nil {
		return source.Inventory{}, err
	}
	for _, org := range s.opts.Orgs {
		if s.opts.Filter.ExcludesOwner(org) {
			continue
		}
		if !source.ValidSegment(org) {
			return source.Inventory{}, errors.New("invalid Gitea/Forgejo organization")
		}
		page, err := s.list(ctx, "orgs/"+org+"/repos")
		if err != nil {
			if forgeapi.HasStatus(err, http.StatusNotFound) {
				err = &source.OrgNotFound{Name: org}
			}
			return source.Inventory{}, err
		}
		entries = append(entries, page...)
	}
	seen := make(map[string]int)
	var repos []source.Repository
	for _, entry := range entries {
		owner, name := entry.Owner.Login, entry.Name
		if entry.ID <= 0 || !source.ValidSegment(owner) || !source.ValidSegment(name) || !s.api.MatchesCloneURL(entry.CloneURL, owner, name) {
			return source.Inventory{}, errors.New("Gitea/Forgejo listing contains an invalid repository identity or clone URL")
		}
		u := s.api.CloneURL(owner, name)
		id := strconv.FormatInt(entry.ID, 10)
		private := entry.Private == nil || *entry.Private || entry.Internal
		if i, ok := seen[id]; ok {
			repos[i].Private = repos[i].Private || private
			continue
		}
		seen[id] = len(repos)
		repos = append(repos, source.Repository{ID: id, Host: strings.ToLower(u.Hostname()), Owner: owner, Name: name,
			FullName: owner + "/" + name, CloneURL: u.String(), DefaultBranch: entry.DefaultBranch, Description: entry.Description,
			Homepage: entry.Website, Topics: entry.Topics, Private: private, Fork: entry.Fork, Archived: entry.Archived, HasWiki: entry.HasWiki, PushedAt: entry.UpdatedAt})
	}
	return s.opts.Filter.Apply(repos), nil
}

func (s *Source) list(ctx context.Context, endpoint string) ([]forgeapi.Repo, error) {
	const limit = 50
	var entries []forgeapi.Repo
	seen := make(map[int64]bool)
	expectedTotal := -1
	for page := 1; ; page++ {
		var result []forgeapi.Repo
		query := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)}}
		headers, err := s.api.Do(ctx, http.MethodGet, endpoint, query, nil, &result)
		if err != nil {
			return nil, err
		}
		if result == nil {
			return nil, errors.New("Gitea/Forgejo repository listing must be an array")
		}
		anyNew := false
		for _, repo := range result {
			anyNew = anyNew || !seen[repo.ID]
			seen[repo.ID] = true
		}
		if len(result) > 0 && !anyNew {
			return nil, errors.New("Gitea/Forgejo repository listing repeated a page")
		}
		entries = append(entries, result...)
		next := false
		for _, link := range headers.Values("Link") {
			next = next || strings.Contains(link, `rel="next"`) || strings.Contains(link, `rel=next`)
		}
		if total, err := strconv.Atoi(headers.Get("X-Total-Count")); err == nil && total > expectedTotal {
			expectedTotal = total
		}
		if expectedTotal >= 0 {
			next = next || len(entries) < expectedTotal
		}
		if !next && len(result) < limit {
			return entries, nil
		}
		if len(result) == 0 {
			return nil, errors.New("Gitea/Forgejo repository listing ended before its advertised final page")
		}
	}
}
