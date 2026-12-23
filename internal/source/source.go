// Package source defines discovery and authentication for Git hosting platforms.
package source

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Source interface {
	ID() string
	Credentials() Credentials
	List(context.Context) ([]Repository, error)
}

// ArchiveSource downloads a repository default-branch .tar.gz archive when Git transport is unavailable.
type ArchiveSource interface {
	DownloadArchive(ctx context.Context, repo Repository, dst io.Writer) error
}

type Credentials struct {
	Username string
	Token    string
}

type Repository struct {
	ID            string   `json:"id"`
	Host          string   `json:"host"`
	Owner         string   `json:"owner"`
	Name          string   `json:"name"`
	FullName      string   `json:"full_name"`
	CloneURL      string   `json:"clone_url"`
	DefaultBranch string   `json:"default_branch"`
	Description   string   `json:"description"`
	Topics        []string `json:"topics"`
	Homepage      string   `json:"homepage"`
	Private       bool     `json:"private"`
	Fork          bool     `json:"fork"`
	Archived      bool     `json:"archived"`
	HasWiki       bool     `json:"has_wiki"`

	License    string    `json:"license"`
	ForkSource string    `json:"fork_source,omitempty"`
	PushedAt   time.Time `json:"pushed_at"`
}

// HTTPError carries only safe diagnostic text and structured retry information.
type HTTPError struct {
	Status      int
	RateLimited bool
	RetryAfter  time.Duration
	Operation   string
	Detail      string
}

func (e *HTTPError) Error() string {
	if e.RateLimited {
		return fmt.Sprintf("%s: HTTP %d rate limit", e.Operation, e.Status)
	}
	if !e.RateLimited && e.Detail != "" {
		return fmt.Sprintf("%s: HTTP %d (%s)", e.Operation, e.Status, e.Detail)
	}
	if e.Status == 401 || e.Status == 403 {
		return fmt.Sprintf("%s: HTTP %d; check token permissions and account access", e.Operation, e.Status)
	}
	return fmt.Sprintf("%s: HTTP %d", e.Operation, e.Status)
}

func RetryDelay(headers http.Header, now time.Time) time.Duration {
	var delay time.Duration
	if raw := headers.Get("Retry-After"); raw != "" {
		if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil && seconds >= 0 {
			delay = time.Duration(seconds) * time.Second
		} else if date, err := http.ParseTime(raw); err == nil {
			delay = date.Sub(now)
		}
	}
	if epoch, err := strconv.ParseInt(headers.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		delay = max(delay, time.Unix(epoch, 0).Sub(now))
	}
	return max(0, delay)
}

func IsRateLimit(status int, headers http.Header, message string) bool {
	if status == 429 {
		return true
	}
	if status != 403 {
		return false
	}
	message = strings.ToLower(message)
	return headers.Get("Retry-After") != "" || headers.Get("X-RateLimit-Remaining") == "0" || strings.Contains(message, "rate limit") || strings.Contains(message, "abuse detection")
}

// CleanURL accepts the credential-free HTTP(S) clone URLs.
func CleanURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("expected a credential-free HTTP(S) URL without a query or fragment")
	}
	return u, nil
}

// Gist and Star are the account assets retained by a GitHub backup.
type Gist struct {
	ID          string    `json:"id"`
	CloneURL    string    `json:"clone_url"`
	URL         string    `json:"url"`
	Description string    `json:"description"`
	Public      bool      `json:"public"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Star struct {
	FullName    string    `json:"full_name"`
	URL         string    `json:"url"`
	Description string    `json:"description"`
	StarredAt   time.Time `json:"starred_at"`
}

type AccountSource interface {
	Gists(context.Context) ([]Gist, error)
	Starred(context.Context) ([]Star, error)
}

// OrgNotFound denotes an organization that is missing or inaccessible to the token.
type OrgNotFound struct{ Name string }

func (e *OrgNotFound) Error() string {
	return fmt.Sprintf("organization %q returned HTTP 404; check orgs configuration and token access", e.Name)
}
