package gitcmd

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mankvis/octobackup/internal/source"
)

func (c *Client) Bare(ctx context.Context, dir string) bool { return c.checkBare(ctx, dir) == nil }

func (c *Client) Verify(ctx context.Context, dir string) error {
	if err := c.checkBare(ctx, dir); err != nil {
		return err
	}
	_, err := c.local(ctx, dir, "fsck", "--no-dangling")
	return err
}

// PullWiki leaves an existing backup in place when the remote Wiki is missing.
func (c *Client) PullWiki(ctx context.Context, dir string, repo source.Repository, creds source.Credentials, tracked bool) (bool, error) {
	remote, err := source.CleanURL(repo.CloneURL)
	if err != nil {
		return false, err
	}
	auth := newAuth(remote, creds)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		err = c.clone(ctx, dir, repo, auth, true)
		if err == nil {
			_, err = os.Lstat(dir)
			return err == nil, errUnlessMissing(err)
		}
		return false, wikiError(auth, err)
	} else if err != nil {
		return false, err
	}
	if err := c.update(ctx, dir, repo, auth, false, tracked); err != nil {
		return false, wikiError(auth, err)
	}
	return true, nil
}

func errUnlessMissing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func wikiError(auth authConfig, err error) error {
	var httpErr *source.HTTPError
	if errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound {
		return nil
	}
	return auth.redactError(err)
}

// FetchLFS blocks the Git LFS crash-log directory before sending credentials.
// Git LFS diagnostic logs can otherwise contain GIT_CONFIG_VALUE_0 verbatim.
func (c *Client) FetchLFS(ctx context.Context, dir, rawURL string, creds source.Credentials) error {
	remote, err := source.CleanURL(rawURL)
	if err != nil {
		return err
	}
	if err := c.checkBare(ctx, dir); err != nil {
		return err
	}
	storage, err := filepath.Abs(filepath.Join(dir, "lfs"))
	if err != nil {
		return err
	}
	if err := os.Mkdir(storage, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(storage); err != nil || !info.IsDir() {
		return errors.New("LFS storage must be a real directory")
	}
	logs := filepath.Join(storage, "logs")
	file, err := os.OpenFile(logs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err := file.Close(); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(logs); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return errors.New("LFS crash-log path must be an empty regular file")
	}
	auth := newAuth(remote, creds)
	endpoint := strings.TrimRight(remote.String(), "/") + "/info/lfs"
	_, err = c.run(ctx, auth, "-C", dir, "--git-dir=.", "-c", "lfs.storage="+storage,
		"-c", "lfs.url="+endpoint, "lfs", "fetch", "--all")
	if err == nil || ctx.Err() != nil {
		return err
	}
	// LFS errors may also include signed download URLs. Keep structured statuses only.
	var failure *commandError
	if errors.As(err, &failure) {
		if limited := source.IsRateLimit(failure.status, nil, failure.text); limited || failure.status == 401 || failure.status == 403 {
			return &source.HTTPError{Operation: "Git LFS fetch", Status: failure.status, RateLimited: limited}
		}
	}
	return errors.New("git lfs fetch --all failed")
}

func (c *Client) Push(ctx context.Context, dir, rawURL string, creds source.Credentials) error {
	remote, err := source.CleanURL(rawURL)
	if err != nil {
		return err
	}
	if err := c.checkBare(ctx, dir); err != nil {
		return err
	}
	if hasRefs, err := c.hasRefs(ctx, dir); !hasRefs || err != nil {
		return err
	}
	auth := newAuth(remote, creds)
	_, err = c.run(ctx, auth, "-C", dir, "--git-dir=.", "push", "--no-verify", "--no-recurse-submodules", "--no-follow-tags", "--",
		remote.String(), "refs/heads/*:refs/heads/*", "refs/tags/*:refs/tags/*")
	if err == nil || ctx.Err() != nil {
		return err
	}
	var failure *commandError
	if errors.As(err, &failure) {
		if limited := source.IsRateLimit(failure.status, nil, failure.text); limited || failure.status == 401 || failure.status == 403 {
			return &source.HTTPError{Operation: "Git push", Status: failure.status, RateLimited: limited}
		}
	}
	return auth.redactError(err)
}
