// Package backup orchestrates repository discovery, local Git backups and run history.
package backup

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
	"github.com/Mankvis/octobackup/internal/version"
)

const (
	Incremental = "incremental"
	Full        = "full"
)

type Git interface {
	Usable(ctx context.Context, dir string) bool
	Pull(ctx context.Context, dir string, repo source.Repository, credentials source.Credentials, prune, tracked bool) (empty bool, err error)
	PullWiki(context.Context, string, source.Repository, source.Credentials, bool) (bool, error)
	FetchLFS(context.Context, string, string, source.Credentials) error
	Verify(context.Context, string) error
}

type Runner struct {
	cfg          config.Backup
	sources      []source.Source
	git          Git
	store        state.StateStore
	heartbeat    config.Heartbeat
	webhook      config.Webhook
	sourceConfig map[string]config.Source
	targets      []target.SyncTarget
	log          *slog.Logger
	redact       *strings.Replacer
	now          func() time.Time
	freeDisk     func(string) (uint64, error)
	mu           sync.Mutex
	active       *ActiveRun
	done         chan struct{}
}

func New(cfg config.Config, sources []source.Source, git Git, store state.StateStore, logger *slog.Logger, targets ...target.SyncTarget) *Runner {
	var secrets []string
	addSecret := func(value string) {
		if value != "" {
			secrets = append(secrets, value, "[REDACTED]", url.QueryEscape(value), "[REDACTED]", url.PathEscape(value), "[REDACTED]")
		}
	}
	for _, s := range sources {
		creds := s.Credentials()
		if creds.Token != "" {
			addSecret(base64.StdEncoding.EncodeToString([]byte(creds.Username + ":" + creds.Token)))
			addSecret(creds.Token)
		}
	}
	for _, t := range cfg.Targets {
		if t.Token != "" {
			addSecret(base64.StdEncoding.EncodeToString([]byte("x-access-token:" + t.Token)))
			addSecret(base64.StdEncoding.EncodeToString([]byte("oauth2:" + t.Token)))
			addSecret(t.Token)
		}
		addSecret(t.ClientSecret)
		if t.Type == "webdav" && t.Username != "" && t.Token != "" {
			addSecret(base64.StdEncoding.EncodeToString([]byte(t.Username + ":" + t.Token)))
		}
		var oauth map[string]any
		if json.Unmarshal([]byte(t.Token), &oauth) == nil {
			for _, key := range []string{"access_token", "refresh_token"} {
				if v, ok := oauth[key].(string); ok {
					addSecret(v)
				}
			}
		}
	}
	for _, a := range cfg.Accounts {
		if a.Token != "" {
			addSecret(base64.StdEncoding.EncodeToString([]byte("x-access-token:" + a.Token)))
			addSecret(a.Token)
		}
	}
	addSecret(cfg.HTTP.Token)
	entries := make(map[string]config.Source, len(cfg.Sources))
	for _, s := range cfg.Sources {
		entries[s.ID] = s
	}
	return &Runner{cfg: cfg.Backup, sources: sources, git: git, store: store, heartbeat: cfg.Heartbeat, webhook: cfg.Notifications.Webhook,
		sourceConfig: entries, targets: targets, log: logger, redact: strings.NewReplacer(secrets...), now: time.Now, freeDisk: freeDiskMB}
}

func (r *Runner) Active() *ActiveRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return nil
	}
	snapshot := *r.active
	return &snapshot
}

func (r *Runner) Snapshot() (state.Snapshot, error) { return r.store.Snapshot() }

type execution struct {
	ActiveRun
	lock *os.File
	done chan struct{}
}

func (r *Runner) begin(ctx context.Context, mode string) (execution, error) {
	if mode != Incremental && mode != Full {
		return execution{}, errors.New("invalid backup mode")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return execution{}, err
	}
	if r.active != nil {
		return execution{}, &ConflictError{RunID: r.active.ID, RetryAfter: retryAfterSeconds}
	}
	now := r.now()
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return execution{}, err
	}
	active := ActiveRun{ID: fmt.Sprintf("%s-%x", now.Format("20060102-150405"), random), Mode: mode, StartedAt: now}
	lock, err := acquireLock(r.cfg.DataDir, active)
	if err != nil {
		return execution{}, err
	}
	done := make(chan struct{})
	r.active, r.done = &active, done
	return execution{ActiveRun: active, lock: lock, done: done}, nil
}

func (r *Runner) Start(ctx context.Context, mode string) (string, error) {
	run, err := r.begin(ctx, mode)
	if err != nil {
		return "", err
	}
	go func() { _ = r.execute(ctx, run) }()
	return run.ID, nil
}

func (r *Runner) Run(ctx context.Context, mode string) error {
	run, err := r.begin(ctx, mode)
	if err != nil {
		return err
	}
	return r.execute(ctx, run)
}

func (r *Runner) Wait() {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (r *Runner) execute(ctx context.Context, active execution) error {
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		releaseLock(active.lock)
		r.active, r.done = nil, nil
		close(active.done)
	}()
	run := state.Run{ID: active.ID, Mode: active.Mode, StartedAt: active.StartedAt, Status: "running"}
	r.log.Info("backup started", "run_id", run.ID, "mode", run.Mode)
	err := r.store.Update(func(s *state.Snapshot) {
		// An interrupted process can leave in-progress state for the next lock holder.
		if s.LastRun != nil && s.LastRun.Status == "running" {
			interrupted := *s.LastRun
			interrupted.Status = "interrupted"
			interrupted.FinishedAt = &run.StartedAt
			s.RecentRuns = append([]state.Run{interrupted}, s.RecentRuns...)
		}
		s.LastRun = &run
	})
	if err == nil {
		err = r.backup(ctx, &run)
	}
	finished := r.now()
	run.FinishedAt = &finished
	switch {
	case ctx.Err() != nil:
		run.Status = "cancelled"
		err = errors.Join(err, ctx.Err())
	case err != nil:
		run.Status = "failed"
		if run.Summary.Updated+run.Summary.Skipped+run.Summary.Empty > 0 && !isBreaker(err) {
			run.Status = "partial_success"
		}
	case run.Status == "skipped":
	case run.Summary.Failed == 0:
		run.Status = "success"
	case run.Summary.Failed == run.Summary.Total:
		run.Status = "failed"
		err = errors.New("all repositories failed")
	default:
		run.Status = "partial_success"
		err = fmt.Errorf("%d repositories failed", run.Summary.Failed)
	}
	if err != nil {
		run.Error = r.redact.Replace(err.Error())
	}
	saveErr := r.store.Update(func(s *state.Snapshot) {
		s.LastRun = &run
		s.RecentRuns = append([]state.Run{run}, s.RecentRuns...)
	})
	err = errors.Join(err, saveErr)
	if err != nil {
		r.log.Error("backup finished with errors", "run_id", run.ID, "status", run.Status, "summary", run.Summary, "error", r.redact.Replace(err.Error()))
	} else {
		r.log.Info("backup finished", "run_id", run.ID, "status", run.Status, "summary", run.Summary)
	}
	r.sendHeartbeat(ctx, err == nil)
	r.sendWebhook(ctx, run, err != nil)
	if err != nil {
		return errors.New(r.redact.Replace(err.Error()))
	}
	return nil
}

func (r *Runner) backup(ctx context.Context, run *state.Run) error {
	if len(r.sources) == 0 {
		r.log.Info("no backup sources configured; skipping backup run")
		run.Status = "skipped"
		return nil
	}
	reposDir := filepath.Join(r.cfg.DataDir, "repos")
	if err := secureDirs(r.cfg.DataDir, "repos"); err != nil {
		return err
	}
	if err := r.checkDisk(); err != nil {
		return err
	}
	if err := r.recoverRepairs(ctx); err != nil {
		return err
	}
	for _, root := range []string{reposDir, filepath.Join(r.cfg.DataDir, "gists")} {
		if info, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return errors.New("backup storage must be a real directory")
			}
			if err := cleanTemps(ctx, root, r.log); err != nil {
				return fmt.Errorf("clean interrupted clones: %w", err)
			}
		}
	}
	snapshot, err := r.store.Snapshot()
	if err != nil {
		return err
	}
	if err := r.recoverArchives(snapshot); err != nil {
		return err
	}
	jobs, observed, err := r.discover(ctx, snapshot)
	if err != nil {
		return err
	}
	r.log.Info("repository discovery finished", "run_id", run.ID, "sources", len(r.sources), "repositories", len(jobs))
	run.Summary.Total = len(jobs)
	if err := r.runJobs(ctx, run, jobs); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.checkDisk(); err != nil {
		return err
	}
	assetErr := r.backupAccounts(ctx)
	if isBreaker(assetErr) || ctx.Err() != nil {
		return errors.Join(assetErr, ctx.Err())
	}
	if run.Summary.Failed > 0 && run.Summary.Failed == run.Summary.Total {
		return assetErr
	}
	if err := r.checkDisk(); err != nil {
		return errors.Join(assetErr, err)
	}
	if r.cfg.OrphanRepos == "archive" {
		if err := r.archiveOrphans(ctx, run.ID, observed); err != nil {
			return errors.Join(assetErr, err)
		}
	}
	return errors.Join(assetErr, r.distribute(ctx, run.ID, jobs))
}

type circuitBreaker struct{ message string }

func (e *circuitBreaker) Error() string { return e.message }
func breakRun(format string, args ...any) error {
	return &circuitBreaker{message: fmt.Sprintf(format, args...)}
}
func isBreaker(err error) bool {
	var breaker *circuitBreaker
	return errors.As(err, &breaker)
}
func sourceBreaker(err error) bool {
	var httpErr *source.HTTPError
	var orgErr *source.OrgNotFound
	return errors.As(err, &orgErr) || (errors.As(err, &httpErr) && (httpErr.Status == 401 || httpErr.Status == 403 || httpErr.RateLimited))
}

func (r *Runner) checkDisk() error {
	free, err := r.freeDisk(r.cfg.DataDir)
	if err != nil {
		return fmt.Errorf("check free disk space: %w", err)
	}
	if free < uint64(r.cfg.MinFreeDiskMB) {
		return breakRun("disk space circuit breaker: %d MiB available, %d MiB required", free, r.cfg.MinFreeDiskMB)
	}
	return nil
}

func safeRepoPath(p string) bool {
	parts := strings.Split(p, "/")
	return len(parts) == 3 && source.ValidSegment(parts[0]) && source.ValidSegment(parts[1]) && source.ValidSegment(parts[2]) && strings.HasSuffix(parts[2], ".git")
}

type task struct {
	key       string
	repo      source.Repository
	creds     source.Credentials
	local     string
	prior     state.Repository
	tracked   bool
	skip      bool
	wikiPath  string
	namespace string
	lfs       bool
	prune     bool
	archive   source.ArchiveSource
}

func (r *Runner) discover(ctx context.Context, snapshot state.Snapshot) ([]task, map[string]map[string]bool, error) {
	owners := make(map[string]string)
	paths := make(map[string]string)
	seen := make(map[string]bool)
	history := make(map[string]bool)
	for _, repo := range snapshot.Repos {
		if !safeRepoPath(repo.LocalPath) || !source.ValidSegment(repo.Host) || !source.ValidSegment(repo.SourceID) || !source.ValidSegment(repo.RepoID) ||
			(repo.WikiPath != "" && repo.WikiPath != strings.TrimSuffix(repo.LocalPath, ".git")+".wiki.git") {
			return nil, nil, errors.New("backup state contains an invalid repository path or identity")
		}
		history[repo.SourceID] = true
		if repo.Status == "archived" {
			continue
		}
		local := strings.ToLower(repo.LocalPath)
		identity := backupIdentity(repo.Host, repo.Namespace, repo.RepoID)
		if owner, ok := owners[local]; ok && owner != identity {
			return nil, nil, errors.New("backup state assigns a path to multiple repositories")
		}
		owners[local] = identity
		if previous, ok := paths[identity]; !ok || repo.LocalPath < previous {
			paths[identity] = repo.LocalPath
		}
	}
	var jobs []task
	observed := make(map[string]map[string]bool)
	for _, s := range r.sources {
		archive, hasArchive := s.(source.ArchiveSource)
		var inv source.Inventory
		var err error
		if inventory, ok := s.(source.InventorySource); ok {
			inv, err = inventory.Inventory(ctx)
		} else {
			inv.All, err = s.List(ctx)
			inv.Selected = inv.All
		}
		if err != nil {
			if sourceBreaker(err) {
				return nil, nil, breakRun("discovery circuit breaker for %s: %v", s.ID(), err)
			}
			return nil, nil, fmt.Errorf("discover repositories for %s: %w", s.ID(), err)
		}
		if len(inv.All) == 0 && history[s.ID()] {
			return nil, nil, breakRun("discovery circuit breaker for %s: no repositories returned, but backup history exists", s.ID())
		}
		present := make(map[string]bool, len(inv.All))
		observed[s.ID()] = present
		for _, repo := range inv.All {
			present[repo.ID] = true
		}
		entry := r.sourceConfig[s.ID()]
		namespace := ""
		if entry.BaseURL != "" {
			base, err := source.CleanURL(entry.BaseURL)
			if err != nil {
				return nil, nil, err
			}
			base = base.JoinPath("/")
			base.Host = strings.ToLower(base.Host)
			namespace = strings.TrimRight(base.String(), "/")
		}
		for _, repo := range inv.Selected {
			u, err := source.CleanURL(repo.CloneURL)
			if err != nil || !strings.EqualFold(u.Hostname(), repo.Host) || !source.ValidSegment(repo.Host) || !source.ValidSegment(repo.Owner) || !source.ValidSegment(repo.Name) || !source.ValidSegment(repo.ID) {
				return nil, nil, errors.New("source returned an invalid repository path or identity")
			}
			key := state.Key(s.ID(), repo.ID)
			if seen[key] {
				continue
			}
			seen[key] = true
			prior, tracked := snapshot.Repos[key]
			local := strings.Join([]string{repo.Host, repo.Owner, repo.Name + ".git"}, "/")
			identity := backupIdentity(repo.Host, namespace, repo.ID)
			if tracked && (!strings.EqualFold(prior.Host, repo.Host) || prior.Namespace != namespace) {
				return nil, nil, fmt.Errorf("repository platform origin changed for %s", key)
			}
			if tracked && prior.Status != "archived" {
				local = prior.LocalPath
			} else if existing, ok := paths[identity]; ok {
				local = existing
			}
			pathKey := strings.ToLower(local)
			if owner, ok := owners[pathKey]; ok && owner != identity {
				return nil, nil, fmt.Errorf("backup path %s is owned by another repository; refusing to overwrite it", local)
			}
			owners[pathKey], paths[identity] = identity, local
			if prior.Status == "archived" {
				prior = state.Repository{}
				tracked = false
			}
			job := task{key: key, repo: repo, creds: s.Credentials(), local: local, prior: prior, tracked: tracked, namespace: namespace, lfs: entry.IncludeLFS, prune: r.cfg.PruneRefs}
			if hasArchive {
				job.archive = archive
			}
			if entry.IncludeWikis && repo.HasWiki {
				job.wikiPath = strings.TrimSuffix(local, ".git") + ".wiki.git"
			}
			jobs = append(jobs, job)
		}
	}
	for _, repo := range snapshot.Repos {
		if repo.Status != "archived" && repo.WikiPath != "" && owners[strings.ToLower(repo.WikiPath)] != "" {
			return nil, nil, errors.New("a repository path conflicts with a saved Wiki")
		}
	}
	for _, job := range jobs {
		if job.wikiPath != "" && owners[strings.ToLower(job.wikiPath)] != "" {
			return nil, nil, errors.New("a repository path conflicts with a Wiki")
		}
	}
	return jobs, observed, nil
}

func backupIdentity(host, namespace, id string) string {
	if namespace == "" {
		namespace = strings.ToLower(host)
	}
	return namespace + "\x00" + id
}

func secureDirs(root string, segments ...string) error {
	for _, name := range segments {
		root = filepath.Join(root, name)
		if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err := os.Lstat(root)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("backup directory is not a real directory: %s", root)
		}
	}
	return nil
}

func cleanTemps(ctx context.Context, root string, logger *slog.Logger) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if ctx.Err() != nil || path == root {
				return err
			}
			if logger != nil {
				logger.Warn("skipping unreadable path while cleaning staging directories", "error", err)
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() || path == root {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// Only repository siblings can be staging directories. Owner names may
		// themselves end in .tmp, and Git can use arbitrary names within a backup.
		depth := 2
		if filepath.Base(root) == "gists" {
			depth = 1
		}
		if strings.Count(relative, string(filepath.Separator)) < depth {
			return nil
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".git.tmp") || strings.HasSuffix(name, ".git.repair.tmp") {
			if err := os.RemoveAll(path); err != nil {
				if logger != nil {
					logger.Warn("failed to remove stale staging directory", "error", err)
				}
			}
		}
		return filepath.SkipDir
	})
}

func (r *Runner) sendHeartbeat(ctx context.Context, success bool) {
	url := r.heartbeat.FailureURL
	if success {
		url = r.heartbeat.URL
	}
	if url == "" {
		return
	}
	// Shutdown cancels Git immediately. Give the final heartbeat a separate bound.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		r.log.Warn("invalid heartbeat URL")
		return
	}
	req.Header.Set("User-Agent", version.UserAgent)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		r.log.Warn("heartbeat request failed")
		return
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.log.Warn("heartbeat returned an error", "http_status", resp.StatusCode)
	}
}

func jitter(interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	// Subtract from the maximum before adding jitter to avoid duration overflow.
	const maxDuration = time.Duration(1<<63 - 1)
	room := min(interval/5, maxDuration-interval)
	if room == 0 {
		return interval
	}
	return interval + time.Duration(mathrand.Int64N(int64(room)+1))
}
