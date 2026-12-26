// Package gitcmd manages local bare backups with the system Git executable.
package gitcmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/version"
)

// ErrInvalidBareRepo indicates an existing backup directory is no longer a valid bare Git repository.
var ErrInvalidBareRepo = errors.New("backup path is not a valid bare Git repository")

type Client struct {
	binary    string
	retryBase time.Duration
	http      *http.Client
}

func New() *Client { return NewWithBinary("git") }

func NewWithBinary(binary string) *Client {
	return &Client{binary: binary, retryBase: time.Second, http: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Usable checks whether this bare repository can satisfy a skip decision.
func (c *Client) Usable(ctx context.Context, dir string) bool {
	if err := c.checkBare(ctx, dir); err != nil {
		return false
	}
	if _, err := c.local(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return false
	}
	hasRefs, err := c.hasRefs(ctx, dir)
	return err == nil && hasRefs
}

// Pull initializes or updates a bare repository and reports whether it has no branch or tag refs.
func (c *Client) Pull(ctx context.Context, dir string, repo source.Repository, creds source.Credentials, prune, tracked bool) (bool, error) {
	remote, err := source.CleanURL(repo.CloneURL)
	if err != nil {
		return false, err
	}
	auth := newAuth(remote, creds)
	_, err = os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = c.clone(ctx, dir, repo, auth, false)
	case err == nil:
		err = c.update(ctx, dir, repo, auth, prune, tracked)
	}
	if err != nil {
		return false, auth.redactError(err)
	}
	hasRefs, err := c.hasRefs(ctx, dir)
	return !hasRefs, auth.redactError(err)
}

func (c *Client) clone(ctx context.Context, dir string, repo source.Repository, auth authConfig, skipEmpty bool) error {
	tmp := dir + ".tmp"
	// Reserve the path before invoking Git, so cleanup only removes our own directory.
	if err := os.Mkdir(tmp, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := c.withRetry(ctx, auth, func() error {
		if _, err := c.run(ctx, auth, "clone", "--bare", "--", repo.CloneURL, tmp); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if cleanupErr := os.RemoveAll(tmp); cleanupErr != nil {
				return fmt.Errorf("clean failed clone: %w", cleanupErr)
			}
			if cleanupErr := os.Mkdir(tmp, 0700); cleanupErr != nil {
				return fmt.Errorf("prepare clone retry: %w", cleanupErr)
			}
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	if err := c.configure(ctx, tmp); err != nil {
		return err
	}
	if hasRefs, err := c.hasRefs(ctx, tmp); err != nil || (!hasRefs && skipEmpty) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func (c *Client) update(ctx context.Context, dir string, repo source.Repository, auth authConfig, prune, tracked bool) error {
	if err := c.checkBare(ctx, dir); err != nil {
		return err
	}
	origin, err := c.local(ctx, dir, "config", "--local", "--get-all", "remote.origin.url")
	if !tracked && (err != nil || origin != repo.CloneURL) {
		return errors.New("existing backup has no matching origin; refusing to overwrite it")
	}
	if origin != repo.CloneURL || err != nil {
		if _, err := c.local(ctx, dir, "config", "--local", "--replace-all", "remote.origin.url", repo.CloneURL); err != nil {
			return err
		}
	}
	if err := c.configure(ctx, dir); err != nil {
		return err
	}
	// The explicit refspec includes tags, which Git itself prunes with --prune.
	args := []string{"-C", dir, "--git-dir=.", "remote", "update"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, "origin")
	if err := c.withRetry(ctx, auth, func() error { _, err := c.run(ctx, auth, args...); return err }); err != nil {
		return err
	}
	if repo.DefaultBranch != "" {
		ref := "refs/heads/" + repo.DefaultBranch
		if _, err := c.local(ctx, dir, "show-ref", "--verify", "--quiet", "--", ref); err == nil {
			_, err = c.local(ctx, dir, "symbolic-ref", "HEAD", ref)
			return err
		}
	}
	return nil
}

func (c *Client) configure(ctx context.Context, dir string) error {
	commands := [][]string{
		{"--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/heads/*"},
		{"--add", "remote.origin.fetch", "+refs/tags/*:refs/tags/*"},
		{"fetch.pruneTags", "false"},
		{"fetch.prune", "false"},
		{"remote.origin.prune", "false"},
		{"remote.origin.pruneTags", "false"},
		{"gc.pruneExpire", "never"},
	}
	for _, args := range commands {
		if _, err := c.local(ctx, dir, append([]string{"config", "--local"}, args...)...); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) checkBare(ctx context.Context, dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("backup path is not a directory")
	}
	out, err := c.local(ctx, dir, "rev-parse", "--is-bare-repository")
	if err != nil || out != "true" {
		return ErrInvalidBareRepo
	}
	return nil
}

func (c *Client) hasRefs(ctx context.Context, dir string) (bool, error) {
	out, err := c.local(ctx, dir, "for-each-ref", "--format=%(objecttype)", "refs/heads", "refs/tags")
	return out != "", err
}

func (c *Client) local(ctx context.Context, dir string, args ...string) (string, error) {
	return c.run(ctx, authConfig{}, append([]string{"-C", dir, "--git-dir=."}, args...)...)
}

type authConfig struct {
	remote  *url.URL
	token   string
	encoded string
}

func newAuth(remote *url.URL, creds source.Credentials) authConfig {
	auth := authConfig{remote: remote, token: creds.Token}
	if creds.Token != "" {
		auth.encoded = base64.StdEncoding.EncodeToString([]byte(creds.Username + ":" + creds.Token))
	}
	return auth
}

func (a authConfig) redact(message string) string {
	if a.token == "" {
		return message
	}
	return strings.NewReplacer(a.encoded, "[REDACTED]", url.QueryEscape(a.token), "[REDACTED]", a.token, "[REDACTED]").Replace(message)
}

func (a authConfig) redactError(err error) error {
	if err == nil {
		return nil
	}
	if clean := a.redact(err.Error()); clean != err.Error() {
		return errors.New(clean)
	}
	return err
}

var httpStatus = regexp.MustCompile(`(?i)(?:returned error:|HTTP/[0-9.]+|http code|status code)[[:space:]]+(\d{3})\b`)
var retryAfter = regexp.MustCompile(`(?im)^.*?\bretry-after:[ \t]*([^\r\n]+)`)

type commandError struct {
	text      string
	status    int
	delay     time.Duration
	transient bool
}

func (e *commandError) Error() string { return e.text }

func (c *Client) run(ctx context.Context, auth authConfig, args ...string) (string, error) {
	opts := []string{"-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "http.userAgent=" + version.UserAgent,
		"-c", "protocol.allow=never", "-c", "protocol.http.allow=always", "-c", "protocol.https.allow=always"}
	if len(args) >= 2 && args[0] == "-C" {
		opts = append(opts, "-c", "safe.directory="+args[1])
	}
	cmd := exec.CommandContext(ctx, c.binary, append(opts, args...)...)
	cmd.Env = gitEnv(auth)
	// Git spawns a transport helper. Cancel the entire process group, including
	// helpers still holding the output pipes, before releasing the backup lock.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		raw := stderr.String()
		state := &commandError{text: "git command failed: " + auth.redact(strings.TrimSpace(raw))}
		if raw == "" {
			state.text = "git command failed: " + auth.redact(err.Error())
		}
		if match := httpStatus.FindStringSubmatch(raw); match != nil {
			state.status, _ = strconv.Atoi(match[1])
		}
		if match := retryAfter.FindStringSubmatch(raw); match != nil {
			header := http.Header{"Retry-After": {strings.TrimSpace(match[1])}}
			state.delay = source.RetryDelay(header, time.Now())
		}
		for _, fragment := range []string{"connection reset", "connection timed out", "could not resolve host", "failed to connect", "early eof", "remote end hung up", "unexpected disconnect", "operation timed out", "recv failure", "send failure", "rpc failed", "empty reply from server"} {
			if strings.Contains(strings.ToLower(raw), fragment) {
				state.transient = true
				break
			}
		}
		lower := strings.ToLower(raw)
		if state.status == 0 && (strings.Contains(lower, "authentication failed") || strings.Contains(lower, "could not read username")) {
			state.status = http.StatusUnauthorized
		}
		if state.status == 0 && strings.Contains(lower, "fatal: repository '") && strings.HasSuffix(strings.TrimSpace(lower), "' not found") {
			state.status = http.StatusNotFound
		}
		return "", state
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitEnv(auth authConfig) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		// Also excludes GIT_TRACE*, GIT_CURL_VERBOSE, askpass and inherited configs.
		if strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "LFS_") || key == "LC_ALL" || (auth.token != "" && strings.Contains(value, auth.token)) {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "LC_ALL=C")
	if auth.encoded != "" {
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+auth.remote.Scheme+"://"+auth.remote.Host+"/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+auth.encoded)
	}
	return env
}

func (c *Client) withRetry(ctx context.Context, auth authConfig, op func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := op()
		var failure *commandError
		if !errors.As(err, &failure) {
			return err
		}
		status := failure.status
		limited := source.IsRateLimit(status, nil, failure.text) || (status == 403 && failure.delay > 0)
		delay := failure.delay
		if status == 403 || status == 429 {
			probeLimited, probeDelay := c.rateHeaders(ctx, auth, status)
			limited, delay = limited || probeLimited, max(delay, probeDelay)
		}
		switch {
		case status == 401 || status == 404 || (status == 403 && !limited):
			detail := ""
			if status == 403 && !limited {
				detail = forbiddenDetail(failure.text)
			}
			return &source.HTTPError{Operation: "Git fetch", Status: status, Detail: detail}
		case limited:
			err = &source.HTTPError{Operation: "Git fetch", Status: status, RateLimited: true, RetryAfter: delay}
		case status != 0 && status < 500, status == 0 && !failure.transient:
			return err
		}
		if attempt == 3 {
			return err
		}
		timer := time.NewTimer(max(delay, c.retryBase<<attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func forbiddenDetail(message string) string {
	message = strings.ToLower(message)
	switch {
	case strings.Contains(message, "repository access blocked"), strings.Contains(message, "dmca"), strings.Contains(message, "disabled"):
		return "repository access blocked or disabled on remote"
	case strings.Contains(message, "saml"), strings.Contains(message, "sso"):
		return "organization SAML SSO authorization required for token"
	case strings.Contains(message, "resource not accessible"), strings.Contains(message, "permission"), strings.Contains(message, "denied"):
		return "token lacks access permission to this repository"
	default:
		return ""
	}
}

// Git reports HTTP status via stderr, but doesn't expose headers. On a 403 or
// 429, query the discovery endpoint to distinguish permission failures and read
// a Retry-After or rate reset header without enabling credential-bearing traces.
func (c *Client) rateHeaders(ctx context.Context, auth authConfig, status int) (bool, time.Duration) {
	u := *auth.remote
	u.Path = strings.TrimRight(u.Path, "/") + "/info/refs"
	u.RawPath = ""
	u.RawQuery = "service=git-upload-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
	if err != nil {
		return false, 0
	}
	req.Header.Set("User-Agent", version.UserAgent)
	if auth.encoded != "" {
		req.Header.Set("Authorization", "Basic "+auth.encoded)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, 0
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != status && resp.StatusCode != 403 && resp.StatusCode != 429 {
		return false, 0
	}
	limited := source.IsRateLimit(resp.StatusCode, resp.Header, "")
	if limited {
		return true, source.RetryDelay(resp.Header, time.Now())
	}
	return false, 0
}
