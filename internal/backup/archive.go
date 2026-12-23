package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/state"
)

func (r *Runner) archiveOrphans(ctx context.Context, runID string, observed map[string]map[string]bool) error {
	snapshot, err := r.store.Snapshot()
	if err != nil {
		return err
	}
	retained := make(map[string]bool)
	var missing []string
	for key, record := range snapshot.Repos {
		if record.Status == "archived" {
			continue
		}
		ids, enumerated := observed[record.SourceID]
		owner, _, _ := strings.Cut(record.FullName, "/")
		filter := source.Filter{ExcludeOrgs: r.sourceConfig[record.SourceID].ExcludeOrgs}
		if !enumerated || ids[record.RepoID] || filter.ExcludesOwner(owner) {
			retained[strings.ToLower(record.LocalPath)] = true
			continue
		}
		missing = append(missing, key)
	}
	sort.Strings(missing)
	moved := make(map[string]string)
	for _, key := range missing {
		if err := ctx.Err(); err != nil {
			return err
		}
		record := snapshot.Repos[key]
		pathKey := strings.ToLower(record.LocalPath)
		if retained[pathKey] {
			if err := r.markArchived(key, ""); err != nil {
				return err
			}
			continue
		}
		if path, ok := moved[pathKey]; ok {
			if err := r.markArchived(key, path); err != nil {
				return err
			}
			continue
		}
		parts := strings.Split(record.LocalPath, "/")
		archivePath := strings.Join([]string{parts[0], parts[1], strings.TrimSuffix(parts[2], ".git") + "-" + runID + ".git"}, "/")
		if err := secureDirs(r.cfg.DataDir, "repos", parts[0], parts[1]); err != nil {
			return err
		}
		local := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(record.LocalPath))
		if _, err := os.Lstat(local); errors.Is(err, os.ErrNotExist) && record.LastFullFetchAt == nil && record.WikiPath == "" {
			if err := r.markArchived(key, ""); err != nil {
				return err
			}
			continue
		}
		// Persist the planned destination so recovery can finish an interrupted move.
		if err := r.store.Update(func(s *state.Snapshot) {
			record.ArchivePath = archivePath
			s.Repos[key] = record
		}); err != nil {
			return err
		}
		if err := r.finishArchive(key, record); err != nil {
			return err
		}
		moved[pathKey] = archivePath
	}
	return nil
}

func (r *Runner) recoverArchives(snapshot state.Snapshot) error {
	for key, repo := range snapshot.Repos {
		if repo.Status != "archived" && repo.ArchivePath != "" {
			if err := r.finishArchive(key, repo); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) finishArchive(key string, repo state.Repository) error {
	if !safeRepoPath(repo.LocalPath) || !safeRepoPath(repo.ArchivePath) || filepath.Dir(repo.LocalPath) != filepath.Dir(repo.ArchivePath) ||
		!strings.HasPrefix(repo.ArchivePath, strings.TrimSuffix(repo.LocalPath, ".git")+"-") ||
		(repo.WikiPath != "" && repo.WikiPath != strings.TrimSuffix(repo.LocalPath, ".git")+".wiki.git") {
		return errors.New("invalid orphan archive paths")
	}
	parts := strings.Split(repo.LocalPath, "/")
	if err := secureDirs(r.cfg.DataDir, "repos", parts[0], parts[1]); err != nil {
		return err
	}
	if err := secureDirs(r.cfg.DataDir, "archived", parts[0], parts[1]); err != nil {
		return err
	}
	local := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(repo.LocalPath))
	archived := filepath.Join(r.cfg.DataDir, "archived", filepath.FromSlash(repo.ArchivePath))
	if err := moveArchive(local, archived); err != nil {
		return fmt.Errorf("archive orphan repository: %w", err)
	}
	if repo.WikiPath != "" {
		wiki := filepath.Join(r.cfg.DataDir, "repos", filepath.FromSlash(repo.WikiPath))
		wikiArchive := strings.TrimSuffix(archived, ".git") + ".wiki.git"
		if err := moveArchive(wiki, wikiArchive); err != nil {
			return fmt.Errorf("archive orphan Wiki: %w", err)
		}
	}
	return r.markArchived(key, repo.ArchivePath)
}

func moveArchive(local, archived string) error {
	old, oldErr := os.Lstat(local)
	dest, destErr := os.Lstat(archived)
	switch {
	case oldErr == nil && old.IsDir() && errors.Is(destErr, os.ErrNotExist):
		return os.Rename(local, archived)
	case errors.Is(oldErr, os.ErrNotExist) && destErr == nil && dest.IsDir():
		return nil
	default:
		return errors.New("archive move requires exactly one real backup directory")
	}
}

func (r *Runner) markArchived(key, path string) error {
	return r.store.Update(func(s *state.Snapshot) {
		record := s.Repos[key]
		record.Status, record.ArchivePath = "archived", path
		s.Repos[key] = record
	})
}
