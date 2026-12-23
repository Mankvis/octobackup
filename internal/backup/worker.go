package backup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/atomicfile"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
)

type result struct {
	path      string
	key       string
	repo      state.Repository
	err       error
	cancelled bool
}

func (r *Runner) runJobs(ctx context.Context, run *state.Run, jobs []task) error {
	if len(jobs) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := min(r.cfg.MaxConcurrency, len(jobs))
	queue := make(chan task)
	completed := make(chan result, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range queue {
				completed <- r.runJob(ctx, run.Mode, job)
			}
		}()
	}
	defer wg.Wait()
	defer close(queue)

	var stopErr error
	var next, running, rateFailures, forbiddenFailures int
	activePaths := make(map[string]bool)
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var wait <-chan time.Time
	cancelled := ctx.Done()
	for (next < len(jobs) && stopErr == nil) || running > 0 {
		var dispatch chan task
		var job task
		if stopErr == nil && running < workers && next < len(jobs) && ctx.Err() == nil {
			job = jobs[next]
			if !activePaths[strings.ToLower(job.local)] {
				if !job.skip && r.canSkip(ctx, run.Mode, job) {
					job.skip = true
					jobs[next].skip = true
				}
				if (job.skip && job.wikiPath == "") || wait == nil {
					dispatch = queue
				}
			}
		}
		select {
		case <-cancelled:
			if stopErr == nil {
				stopErr = ctx.Err()
			}
			cancelled = nil
		case <-wait:
			wait = nil
		case dispatch <- job:
			if !job.skip {
				r.log.Info("fetching repository", "run_id", run.ID, "repository", r.redact.Replace(job.repo.FullName), "progress", fmt.Sprintf("%d/%d", next+1, len(jobs)))
			}
			activePaths[strings.ToLower(job.local)] = true
			next++
			running++
			if !job.skip || job.wikiPath != "" {
				if interval := jitter(r.cfg.RequestInterval); interval > 0 {
					if timer == nil {
						timer = time.NewTimer(interval)
					} else {
						timer.Reset(interval)
					}
					wait = timer.C
				}
			}
		case completedJob := <-completed:
			delete(activePaths, strings.ToLower(completedJob.path))
			running--
			if err := r.saveResult(run, completedJob); err != nil {
				stopErr = errors.Join(stopErr, err)
				cancel()
				continue
			}
			if stopErr != nil {
				continue
			}
			var httpErr *source.HTTPError
			switch {
			case isBreaker(completedJob.err):
				stopErr = completedJob.err
			case errors.As(completedJob.err, &httpErr) && httpErr.Status == 401:
				stopErr = breakRun("Git authentication circuit breaker: HTTP 401; check token and account access")
			case errors.As(completedJob.err, &httpErr) && httpErr.RateLimited:
				rateFailures++
				if rateFailures >= 3 {
					stopErr = breakRun("Git rate-limit circuit breaker: three consecutive repositories exhausted their retry budgets")
				}
			case httpErr != nil && httpErr.Status == 403:
				forbiddenFailures++
				if run.Summary.Updated+run.Summary.Skipped+run.Summary.Empty == 0 && forbiddenFailures >= 3 {
					stopErr = breakRun("Git authentication circuit breaker: HTTP 403 on 3 consecutive repositories; check token permissions and account access")
				}
			case completedJob.err == nil:
				rateFailures = 0
				forbiddenFailures = 0
			}
			if stopErr != nil {
				cancel()
			}
		}
	}
	return stopErr
}

func (r *Runner) saveResult(run *state.Run, job result) error {
	if job.cancelled {
		return nil
	}
	repository := r.redact.Replace(job.repo.FullName)
	switch job.repo.Status {
	case "updated":
		run.Summary.Updated++
	case "skipped":
		run.Summary.Skipped++
	case "empty":
		run.Summary.Empty++
	case "failed":
		run.Summary.Failed++
	}
	completedCount := run.Summary.Updated + run.Summary.Skipped + run.Summary.Empty + run.Summary.Failed
	progress := ""
	if run.Summary.Total > 0 {
		progress = fmt.Sprintf("%d/%d", completedCount, run.Summary.Total)
	}
	switch job.repo.Status {
	case "updated":
		if job.repo.SnapshotFallback {
			r.log.Warn("repository backed up via archive snapshot fallback", "run_id", run.ID, "repository", repository, "progress", progress)
		} else {
			r.log.Info("repository updated", "run_id", run.ID, "repository", repository, "progress", progress)
		}
	case "skipped":
		r.log.Info("repository unchanged", "run_id", run.ID, "repository", repository, "progress", progress)
	case "empty":
		r.log.Info("repository empty", "run_id", run.ID, "repository", repository, "progress", progress)
	case "failed":
		r.log.Warn("repository backup failed", "run_id", run.ID, "repository", repository, "progress", progress, "error", r.redact.Replace(job.repo.LastError))
	}
	if err := r.store.Update(func(s *state.Snapshot) {
		s.Repos[job.key] = job.repo
		s.LastRun = run
	}); err != nil {
		return fmt.Errorf("persist repository backup state: %w", err)
	}
	return nil
}

func (r *Runner) runJob(ctx context.Context, mode string, job task) result {
	repoCtx, cancel := context.WithTimeout(ctx, r.cfg.RepoTimeout)
	defer cancel()
	prior := job.prior
	record := prior
	record.SourceID, _, _ = strings.Cut(job.key, ":")
	record.RepoID, record.Host, record.LocalPath, record.Namespace = job.repo.ID, job.repo.Host, job.local, job.namespace
	if !job.tracked {
		record.FullName, record.Private = job.repo.FullName, job.repo.Private
	}
	err := r.backupRepo(repoCtx, mode, job, &record)
	if err != nil {
		// Parent cancellation (shutdown or circuit breaker) should not pollute repository failure state.
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			record.Status = "cancelled"
			return result{path: job.local, key: job.key, repo: record, err: err, cancelled: true}
		}
		record.Status = "failed"
		record.LastError = r.redact.Replace(err.Error())
		record.ConsecutiveFailures++
	} else {
		record.LastError = ""
		record.ConsecutiveFailures = 0
		record.FullName, record.Private = job.repo.FullName, job.repo.Private
		now := r.now()
		record.LastSuccessAt = &now
	}
	return result{path: job.local, key: job.key, repo: record, err: err}
}

func (r *Runner) canSkip(ctx context.Context, mode string, job task) bool {
	if mode == Full || !r.cfg.SkipUnchanged || job.prior.Status == "failed" || (job.lfs && !job.prior.LFSFetched && !job.prior.SnapshotFallback) {
		return false
	}
	prior := job.prior
	if prior.FullName != job.repo.FullName || prior.Private != job.repo.Private || prior.PushedAt == nil || job.repo.PushedAt.IsZero() || !prior.PushedAt.Equal(job.repo.PushedAt) || prior.LastFullFetchAt == nil {
		return false
	}
	elapsed := r.now().Sub(*prior.LastFullFetchAt)
	if elapsed < 0 || elapsed >= r.cfg.ForceRefreshEvery {
		return false
	}
	dir := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(job.local))
	return r.git.Usable(ctx, dir)
}

func (r *Runner) backupRepo(ctx context.Context, mode string, job task, record *state.Repository) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parts := strings.Split(job.local, "/")
	if err := secureDirs(r.cfg.DataDir, "repos", parts[0], parts[1]); err != nil {
		return err
	}
	dir := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(job.local))
	if job.skip {
		record.Status = "skipped"
	} else {
		empty, err := r.pullAndVerify(ctx, mode, dir, job)
		if err != nil {
			var httpErr *source.HTTPError
			if job.archive == nil || !errors.As(err, &httpErr) || httpErr.Status != 403 || httpErr.RateLimited || httpErr.Detail != "repository access blocked or disabled on remote" {
				return err
			}
			empty, fallbackErr := r.pullArchiveFallback(ctx, dir, job)
			if fallbackErr != nil {
				r.log.Warn("archive snapshot fallback failed; retaining Git transport error", "repository", r.redact.Replace(job.repo.FullName), "reason", r.redact.Replace(fallbackErr.Error()))
				return err
			}
			record.SnapshotFallback = true
			record.LFSFetched = false
			now, pushedAt := r.now(), job.repo.PushedAt
			record.LastFullFetchAt, record.PushedAt = &now, &pushedAt
			record.Status = "updated"
			if empty {
				record.Status = "empty"
			}
		} else {
			record.SnapshotFallback = false
			record.LFSFetched = job.lfs
			now, pushedAt := r.now(), job.repo.PushedAt
			record.LastFullFetchAt, record.PushedAt = &now, &pushedAt
			record.Status = "updated"
			if empty {
				record.Status = "empty"
			}
		}
	}
	if job.wikiPath != "" && !record.SnapshotFallback {
		wiki := job.repo
		wiki.CloneURL = strings.TrimSuffix(wiki.CloneURL, ".git") + ".wiki.git"
		wiki.DefaultBranch = ""
		wikiDir := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(job.wikiPath))
		present, err := r.git.PullWiki(ctx, wikiDir, wiki, job.creds, job.prior.WikiPath != "")
		if err != nil {
			return err
		}
		if present {
			record.WikiPath = job.wikiPath
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	metaDir := filepath.Join(r.cfg.DataDir, "metadata", parts[0], parts[1], strings.TrimSuffix(parts[2], ".git"))
	if err := secureDirs(r.cfg.DataDir, "metadata", parts[0], parts[1], strings.TrimSuffix(parts[2], ".git")); err != nil {
		return err
	}
	meta := job.repo
	meta.Description = r.redact.Replace(meta.Description)
	meta.Homepage = r.redact.Replace(meta.Homepage)
	meta.DefaultBranch = r.redact.Replace(meta.DefaultBranch)
	meta.License = r.redact.Replace(meta.License)
	meta.ForkSource = r.redact.Replace(meta.ForkSource)
	if meta.Topics != nil {
		topics := make([]string, len(meta.Topics))
		for i, topic := range meta.Topics {
			topics[i] = r.redact.Replace(topic)
		}
		meta.Topics = topics
	}
	return atomicfile.WriteJSON(filepath.Join(metaDir, "repo_meta.json"), meta)
}
