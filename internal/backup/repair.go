package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Mankvis/octobackup/internal/atomicfile"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/source"
)

const repairSuffix = ".repair.tmp"
const repairStamp = "20060102T150405.000000000Z"

func (r *Runner) pullAndVerify(ctx context.Context, mode, dir string, job task) (bool, error) {
	pull := func() (bool, error) {
		return r.git.Pull(ctx, dir, job.repo, job.creds, job.prune, job.prior.LastFullFetchAt != nil)
	}
	info, statErr := os.Lstat(dir)
	repairable := statErr == nil && info.IsDir() && job.tracked && job.prior.LastFullFetchAt != nil && r.cfg.RepairAfterFailures > 0
	if repairable && job.prior.ConsecutiveFailures >= r.cfg.RepairAfterFailures {
		return r.repair(ctx, dir, job)
	}
	empty, err := pull()
	if err != nil {
		if repairable && !sourceBreaker(err) && ctx.Err() == nil {
			invalidBare := errors.Is(err, gitcmd.ErrInvalidBareRepo)
			if invalidBare || job.prior.ConsecutiveFailures >= r.cfg.RepairAfterFailures-1 || (mode == Full && r.cfg.VerifyOnFull && r.git.Verify(ctx, dir) != nil && ctx.Err() == nil) {
				r.log.Warn("repairing invalid or corrupted local repository", "repository", r.redact.Replace(job.repo.FullName), "reason", r.redact.Replace(err.Error()))
				return r.repair(ctx, dir, job)
			}
		}
		return empty, err
	}
	if mode == Full && r.cfg.VerifyOnFull {
		if err := r.git.Verify(ctx, dir); err != nil {
			if repairable && ctx.Err() == nil {
				return r.repair(ctx, dir, job)
			}
			return false, fmt.Errorf("git fsck: %w", err)
		}
	}
	if job.lfs {
		return empty, r.git.FetchLFS(ctx, dir, job.repo.CloneURL, job.creds)
	}
	return empty, nil
}

type repairRecord struct {
	Local     string `json:"local"`
	Corrupted string `json:"corrupted"`
}

func (r *Runner) repair(ctx context.Context, dir string, job task) (bool, error) {
	if err := r.checkDisk(); err != nil {
		return false, err
	}
	staging := dir + repairSuffix
	empty, err := r.git.Pull(ctx, staging, job.repo, job.creds, false, false)
	if err != nil {
		return false, fmt.Errorf("clone repair candidate: %w", err)
	}
	// Before the journal is written, startup may discard this candidate safely.
	if job.lfs {
		if err := r.git.FetchLFS(ctx, staging, job.repo.CloneURL, job.creds); err != nil {
			return false, fmt.Errorf("fetch LFS for repair candidate: %w", err)
		}
	}
	if err := r.git.Verify(ctx, staging); err != nil {
		_ = os.RemoveAll(staging)
		return false, fmt.Errorf("verify repair candidate: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	sourceID, repoID, _ := strings.Cut(job.key, ":")
	if !source.ValidSegment(sourceID) || !source.ValidSegment(repoID) {
		return false, errors.New("invalid repair backup identity")
	}
	if err := secureDirs(r.cfg.DataDir, "corrupted"); err != nil {
		return false, err
	}
	root := filepath.Join(r.cfg.DataDir, "corrupted")
	prefix := sourceID + "-" + repoID + "-"
	stamp := r.now().UTC()
	var record repairRecord
	for {
		record = repairRecord{Local: job.local, Corrupted: prefix + stamp.Format(repairStamp)}
		_, err := os.Lstat(filepath.Join(root, record.Corrupted))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return false, err
		}
		stamp = stamp.Add(time.Nanosecond)
	}
	journal := filepath.Join(root, record.Corrupted+".repair.json")
	if err := atomicfile.WriteJSON(journal, record); err != nil {
		return false, err
	}
	quarantine := filepath.Join(root, record.Corrupted)
	if err := os.Rename(dir, quarantine); err != nil {
		_ = os.Remove(journal)
		return false, fmt.Errorf("quarantine corrupt repository: %w", err)
	}
	if err := os.Rename(staging, dir); err != nil {
		if restoreErr := os.Rename(quarantine, dir); restoreErr != nil {
			return false, errors.Join(err, restoreErr)
		}
		_ = os.Remove(journal)
		return false, fmt.Errorf("install verified repair: %w", err)
	}
	if err := r.finishRepair(root, journal, prefix); err != nil {
		return false, err
	}
	return empty, nil
}

func (r *Runner) finishRepair(root, journal, prefix string) error {
	if err := pruneCorrupted(root, prefix); err != nil {
		return fmt.Errorf("prune older corrupt copies: %w", err)
	}
	return os.Remove(journal)
}

func pruneCorrupted(root, prefix string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var copies []string
	for _, entry := range entries {
		if stamp, ok := strings.CutPrefix(entry.Name(), prefix); ok && entry.IsDir() {
			if _, err := time.Parse(repairStamp, stamp); err == nil {
				copies = append(copies, entry.Name())
			}
		}
	}
	sort.Strings(copies)
	for _, copy := range copies[:max(0, len(copies)-3)] {
		if err := os.RemoveAll(filepath.Join(root, copy)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) recoverRepairs(ctx context.Context) error {
	root := filepath.Join(r.cfg.DataDir, "corrupted")
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("corrupted backup directory must be a real directory")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(entry.Name(), ".repair.json") {
			continue
		}
		if !entry.Type().IsRegular() {
			return errors.New("repair journal must be a regular file")
		}
		journal := filepath.Join(root, entry.Name())
		raw, err := os.ReadFile(journal)
		if err != nil {
			return err
		}
		var record repairRecord
		if err := json.Unmarshal(raw, &record); err != nil || !safeRepoPath(record.Local) || !source.ValidSegment(record.Corrupted) || entry.Name() != record.Corrupted+".repair.json" {
			return errors.New("invalid repair journal")
		}
		if len(record.Corrupted) <= len(repairStamp) {
			return errors.New("invalid repair quarantine name")
		}
		prefix := record.Corrupted[:len(record.Corrupted)-len(repairStamp)]
		if _, err := time.Parse(repairStamp, strings.TrimPrefix(record.Corrupted, prefix)); err != nil || !strings.HasSuffix(prefix, "-") {
			return errors.New("invalid repair quarantine timestamp")
		}
		parts := strings.Split(record.Local, "/")
		if err := secureDirs(r.cfg.DataDir, "repos", parts[0], parts[1]); err != nil {
			return err
		}
		dir := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(record.Local))
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			staged := dir + repairSuffix
			fallback := filepath.Join(root, record.Corrupted)
			if err := r.git.Verify(ctx, staged); err == nil {
				fallback = staged
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if info, err := os.Lstat(fallback); err != nil || !info.IsDir() {
				return errors.New("interrupted repair has no recoverable directory")
			}
			if err := os.Rename(fallback, dir); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := r.finishRepair(root, journal, prefix); err != nil {
			return err
		}
	}
	return nil
}
