package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/atomicfile"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
	"github.com/Mankvis/octobackup/internal/version"
)

func (r *Runner) distribute(ctx context.Context, runID string, jobs []task) error {
	if len(r.targets) == 0 {
		return nil
	}
	snapshot, err := r.store.Snapshot()
	if err != nil {
		return err
	}
	private := make(map[string]bool)
	for _, job := range jobs {
		local := strings.ToLower(job.local)
		private[local] = private[local] || job.repo.Private
	}
	var failures error
	for _, dest := range r.targets {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		id := dest.ID()
		routed := func(sourceID string) bool {
			for _, targetID := range r.sourceConfig[sourceID].Targets {
				if targetID == id {
					return true
				}
			}
			return false
		}
		var hasRoute bool
		for sourceID := range r.sourceConfig {
			hasRoute = hasRoute || routed(sourceID)
		}
		if !hasRoute {
			continue
		}
		batch := target.Batch{DataDir: r.cfg.DataDir, RunID: runID, LastSuccessCount: snapshot.TargetCounts[id]}
		seen := make(map[string]bool)
		for _, job := range jobs {
			record, exists := snapshot.Repos[job.key]
			local := strings.ToLower(job.local)
			if !exists || !routed(record.SourceID) || seen[local] {
				continue
			}
			switch record.Status {
			case "updated", "skipped", "empty":
				seen[local] = true
				repo := job.repo
				repo.Private = private[local]
				batch.Repositories = append(batch.Repositories, target.Repository{Repository: repo, LocalPath: job.local, WikiPath: record.WikiPath})
			}
		}
		for _, record := range snapshot.Repos {
			if record.Status == "archived" && routed(record.SourceID) {
				batch.Archived = append(batch.Archived, record.LocalPath)
				if record.WikiPath != "" {
					batch.Archived = append(batch.Archived, record.WikiPath)
				}
			}
		}
		syncStart := time.Now()
		r.log.Info("syncing to storage target", "run_id", runID, "target", id, "repositories", len(batch.Repositories))
		count, err := dest.Sync(ctx, batch)
		now := time.Now().UTC()
		if err != nil {
			cleanErr := r.redact.Replace(err.Error())
			r.log.Error("storage target sync failed", "run_id", runID, "target", id, "duration", time.Since(syncStart).Round(time.Millisecond).String(), "error", cleanErr)
			_ = r.store.Update(func(s *state.Snapshot) {
				if s.TargetStates == nil {
					s.TargetStates = make(map[string]state.TargetState)
				}
				s.TargetStates[id] = state.TargetState{LastSyncedAt: &now, LastSyncedCount: count, LastStatus: "failed", LastError: cleanErr}
			})
			failures = errors.Join(failures, fmt.Errorf("sync target %s: %w", id, err))
			continue
		}
		r.log.Info("storage target sync finished", "run_id", runID, "target", id, "synced", count, "duration", time.Since(syncStart).Round(time.Millisecond).String())
		if err := r.store.Update(func(s *state.Snapshot) {
			if s.TargetStates == nil {
				s.TargetStates = make(map[string]state.TargetState)
			}
			s.TargetStates[id] = state.TargetState{LastSyncedAt: &now, LastSyncedCount: count, LastStatus: "success"}
			if count > 0 {
				if s.TargetCounts == nil {
					s.TargetCounts = make(map[string]int)
				}
				s.TargetCounts[id] = count
			}
		}); err != nil {
			return errors.Join(failures, err)
		}
	}
	return failures
}

func (r *Runner) backupAccounts(ctx context.Context) error {
	var failures error
	for _, s := range r.sources {
		entry := r.sourceConfig[s.ID()]
		if !entry.IncludeGists && !entry.IncludeStarred {
			continue
		}
		assets, ok := s.(source.AccountSource)
		if !ok {
			return errors.New("configured source cannot back up account assets")
		}
		if entry.IncludeGists {
			gists, err := assets.Gists(ctx)
			if err == nil {
				err = r.backupGists(ctx, s.Credentials(), gists)
			}
			if sourceBreaker(err) {
				return breakRun("gist circuit breaker for %s: %v", s.ID(), err)
			}
			if err != nil {
				failures = errors.Join(failures, fmt.Errorf("backup gists for %s: %w", s.ID(), err))
			}
		}
		if entry.IncludeStarred {
			stars, err := assets.Starred(ctx)
			if err == nil {
				err = r.backupStars(s.ID(), stars)
			}
			if sourceBreaker(err) {
				return breakRun("starred circuit breaker for %s: %v", s.ID(), err)
			}
			if err != nil {
				failures = errors.Join(failures, fmt.Errorf("backup starred for %s: %w", s.ID(), err))
			}
		}
	}
	return failures
}

func (r *Runner) backupGists(ctx context.Context, creds source.Credentials, gists []source.Gist) error {
	for i, gist := range gists {
		if i > 0 && r.cfg.RequestInterval > 0 {
			timer := time.NewTimer(jitter(r.cfg.RequestInterval))
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		u, err := source.CleanURL(gist.CloneURL)
		if err != nil || !source.ValidSegment(gist.ID) || !source.ValidSegment(u.Hostname()) {
			return errors.New("invalid gist clone URL or identity")
		}
		host := strings.ToLower(u.Hostname())
		if err := secureDirs(r.cfg.DataDir, "gists", host); err != nil {
			return err
		}
		dir := filepath.Join(r.cfg.DataDir, "gists", host, gist.ID+".git")
		gistCtx, cancel := context.WithTimeout(ctx, r.cfg.RepoTimeout)
		_, err = r.git.Pull(gistCtx, dir, source.Repository{CloneURL: gist.CloneURL}, creds, false, false)
		cancel()
		if err != nil {
			return err
		}
		gist.Description, gist.URL = r.redact.Replace(gist.Description), r.redact.Replace(gist.URL)
		if err := atomicfile.WriteJSON(filepath.Join(dir, "gist_meta.json"), gist); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) backupStars(id string, stars []source.Star) error {
	if !source.ValidSegment(id) {
		return errors.New("invalid account source identifier")
	}
	if err := secureDirs(r.cfg.DataDir, "account", id); err != nil {
		return err
	}
	clean := make([]source.Star, len(stars))
	for i, star := range stars {
		star.FullName, star.Description, star.URL = r.redact.Replace(star.FullName), r.redact.Replace(star.Description), r.redact.Replace(star.URL)
		if u, err := url.Parse(star.URL); err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			star.URL = ""
		}
		clean[i] = star
	}
	return atomicfile.WriteJSON(filepath.Join(r.cfg.DataDir, "account", id, "starred.json"), clean)
}

func (r *Runner) sendWebhook(ctx context.Context, run state.Run, failed bool) {
	if !r.webhook.Enabled || (r.webhook.OnFailureOnly && !failed) {
		return
	}
	// Only send fields safe for an unauthenticated status summary.
	data, err := json.Marshal(struct {
		ID         string        `json:"run_id"`
		Status     string        `json:"status"`
		Mode       string        `json:"mode"`
		StartedAt  time.Time     `json:"started_at"`
		FinishedAt *time.Time    `json:"finished_at"`
		Summary    state.Summary `json:"summary"`
	}{run.ID, run.Status, run.Mode, run.StartedAt, run.FinishedAt, run.Summary})
	if err != nil {
		r.log.Warn("could not encode webhook summary")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.webhook.URL, bytes.NewReader(data))
	if err != nil {
		r.log.Warn("invalid webhook request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		r.log.Warn("webhook request failed")
		return
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.log.Warn("webhook returned an error", "http_status", resp.StatusCode)
	}
}
