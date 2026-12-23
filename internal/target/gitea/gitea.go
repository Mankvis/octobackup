// Package gitea publishes backed-up branch and tag refs to Gitea and Forgejo.
package gitea

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/forgeapi"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target"
)

type Git interface {
	Push(context.Context, string, string, source.Credentials) error
}

type Options struct {
	ID, BaseURL, Token, Owner, Visibility string
	Timeout                               time.Duration
}

type Target struct {
	opts Options
	git  Git
	api  *forgeapi.Client
}

func New(opts Options, git Git) (*Target, error) {
	api, err := forgeapi.New(opts.BaseURL, opts.Token)
	if err != nil {
		return nil, err
	}
	if opts.Owner != "" && !source.ValidSegment(opts.Owner) {
		return nil, errors.New("invalid Gitea/Forgejo target owner")
	}
	if opts.Visibility == "" {
		opts.Visibility = "source"
	}
	if opts.Visibility != "source" && opts.Visibility != "private" {
		return nil, errors.New("invalid Gitea/Forgejo target visibility")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Minute
	}
	return &Target{opts: opts, git: git, api: api}, nil
}

func (t *Target) ID() string { return t.opts.ID }

func (t *Target) Probe(ctx context.Context) (target.ProbeResult, error) {
	var user forgeapi.User
	if _, err := t.api.Do(ctx, http.MethodGet, "user", nil, nil, &user); err != nil {
		return target.ProbeResult{}, err
	}
	if !source.ValidSegment(user.Login) {
		return target.ProbeResult{}, errors.New("Gitea/Forgejo API did not return an authenticated user")
	}
	owner := t.opts.Owner
	if owner != "" && !strings.EqualFold(owner, user.Login) {
		var org struct {
			Username string `json:"username"`
		}
		if _, err := t.api.Do(ctx, http.MethodGet, "orgs/"+owner, nil, nil, &org); err != nil {
			return target.ProbeResult{}, err
		}
	}
	return target.ProbeResult{OK: true, Account: user.Login, Message: "Gitea/Forgejo connection successful"}, nil
}

func (t *Target) Sync(ctx context.Context, batch target.Batch) (int, error) {
	if len(batch.Repositories) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, t.opts.Timeout)
	defer cancel()
	var user forgeapi.User
	if _, err := t.api.Do(ctx, http.MethodGet, "user", nil, nil, &user); err != nil {
		return 0, err
	}
	if !source.ValidSegment(user.Login) {
		return 0, errors.New("Gitea/Forgejo API did not return an authenticated user")
	}
	owner, create := user.Login, "user/repos"
	if t.opts.Owner != "" && !strings.EqualFold(t.opts.Owner, user.Login) {
		owner, create = t.opts.Owner, "orgs/"+t.opts.Owner+"/repos"
	}
	seen := make(map[string]bool)
	for _, repo := range batch.Repositories {
		if !source.ValidSegment(repo.Name) {
			return 0, errors.New("invalid Gitea/Forgejo target repository name")
		}
		if lower := strings.ToLower(repo.Name); seen[lower] {
			return 0, errors.New("multiple routed repositories map to the same Gitea/Forgejo target name")
		} else {
			seen[lower] = true
		}
		if t.api.MatchesCloneURL(repo.CloneURL, owner, repo.Name) {
			return 0, errors.New("Gitea/Forgejo target would push a repository back to itself")
		}
	}
	creds := source.Credentials{Username: user.Login, Token: t.opts.Token}
	var failures error
	var count int
	for _, repo := range batch.Repositories {
		if ctx.Err() != nil {
			return count, errors.Join(failures, ctx.Err())
		}
		err := t.push(ctx, batch.DataDir, owner, create, repo, creds)
		if err == nil {
			count++
			continue
		}
		failures = errors.Join(failures, fmt.Errorf("Gitea/Forgejo repository %s: %w", repo.ID, err))
		var httpErr *source.HTTPError
		if errors.As(err, &httpErr) && (httpErr.RateLimited || httpErr.Status == 401 || httpErr.Status == 403) {
			break
		}
	}
	return count, failures
}

func (t *Target) push(ctx context.Context, dataDir, owner, create string, repo target.Repository, creds source.Credentials) error {
	private := repo.Private || t.opts.Visibility == "private"
	endpoint := "repos/" + owner + "/" + repo.Name
	var dest forgeapi.Repo
	_, err := t.api.Do(ctx, http.MethodGet, endpoint, nil, nil, &dest)
	if forgeapi.HasStatus(err, http.StatusNotFound) {
		body := struct {
			Name          string `json:"name"`
			Private       bool   `json:"private"`
			AutoInit      bool   `json:"auto_init"`
			DefaultBranch string `json:"default_branch,omitempty"`
		}{Name: repo.Name, Private: private, DefaultBranch: repo.DefaultBranch}
		_, err = t.api.Do(ctx, http.MethodPost, create, nil, body, &dest)
	}
	if err != nil {
		return err
	}
	if private && (dest.Private == nil || !*dest.Private) {
		return errors.New("destination must be confirmed private before pushing a private backup")
	}
	if !strings.EqualFold(dest.Name, repo.Name) || !strings.EqualFold(dest.Owner.Login, owner) || !t.api.MatchesCloneURL(dest.CloneURL, owner, repo.Name) {
		return errors.New("target API returned an unexpected repository or clone URL")
	}
	return t.git.Push(ctx, filepath.Join(dataDir, "repos", filepath.FromSlash(repo.LocalPath)), t.api.CloneURL(owner, repo.Name).String(), creds)
}
