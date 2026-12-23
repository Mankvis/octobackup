// Package forgeapi implements the REST operations shared by Gitea and Forgejo.
package forgeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/version"
)

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

type User struct {
	Login string `json:"login"`
}

type Repo struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Owner         User      `json:"owner"`
	CloneURL      string    `json:"clone_url"`
	Description   string    `json:"description"`
	Website       string    `json:"website"`
	DefaultBranch string    `json:"default_branch"`
	Private       *bool     `json:"private"`
	Internal      bool      `json:"internal"`
	Fork          bool      `json:"fork"`
	Archived      bool      `json:"archived"`
	HasWiki       bool      `json:"has_wiki"`
	UpdatedAt     time.Time `json:"updated_at"`
	Topics        []string  `json:"topics"`
}

func New(baseURL, token string) (*Client, error) {
	u, err := source.CleanURL(baseURL)
	if err != nil {
		return nil, err
	}
	u = u.JoinPath("/")
	return &Client{base: u, token: token, http: &http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) CloneURL(owner, name string) *url.URL {
	return c.base.JoinPath(owner, name+".git")
}

func (c *Client) Do(ctx context.Context, method, endpoint string, query url.Values, body, dst any) (http.Header, error) {
	u := c.base.JoinPath("api/v1", endpoint)
	u.RawQuery = query.Encode()
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, errors.New("encode Gitea/Forgejo request")
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), payload)
	if err != nil {
		return nil, errors.New("invalid Gitea/Forgejo request")
	}
	req.Header.Set("Authorization", "token "+c.token)
	req.Header.Set("User-Agent", version.UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Gitea/Forgejo API network request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		failure := &source.HTTPError{Operation: "Gitea/Forgejo API", Status: resp.StatusCode,
			RateLimited: source.IsRateLimit(resp.StatusCode, resp.Header, string(text))}
		if failure.RateLimited {
			failure.RetryAfter = source.RetryDelay(resp.Header, time.Now())
		}
		return nil, failure
	}
	const maxResponse = 32 << 20
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxResponse+1))
	if err := decoder.Decode(dst); err != nil || decoder.InputOffset() > maxResponse || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid Gitea/Forgejo API response")
	}
	return resp.Header, nil
}

func (c *Client) MatchesCloneURL(raw, owner, name string) bool {
	u, err := source.CleanURL(raw)
	expected := c.CloneURL(owner, name)
	return err == nil && u.Scheme == expected.Scheme && strings.EqualFold(u.Host, expected.Host) && strings.EqualFold(u.EscapedPath(), expected.EscapedPath())
}

func HasStatus(err error, code int) bool {
	var httpErr *source.HTTPError
	return errors.As(err, &httpErr) && httpErr.Status == code
}
