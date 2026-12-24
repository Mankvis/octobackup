package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/api"
	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/logbuf"
	"github.com/Mankvis/octobackup/internal/scheduler"
	"github.com/Mankvis/octobackup/internal/source"
	giteasource "github.com/Mankvis/octobackup/internal/source/gitea"
	githubsource "github.com/Mankvis/octobackup/internal/source/github"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
	giteatarget "github.com/Mankvis/octobackup/internal/target/gitea"
	githubtarget "github.com/Mankvis/octobackup/internal/target/github"
	gitlabtarget "github.com/Mankvis/octobackup/internal/target/gitlab"
	"github.com/Mankvis/octobackup/internal/target/rclone"
)

type runtimeManager struct {
	mu         sync.RWMutex
	appCtx     context.Context
	configPath string
	cfg        config.Config
	store      state.StateStore
	git        *gitcmd.Client
	logBuf     *logbuf.Buffer
	logger     *slog.Logger
	runner     *backup.Runner
	sched      *scheduler.Scheduler
	stopCron   func()
}

func buildComponents(cfg config.Config, git *gitcmd.Client, store state.StateStore, logger *slog.Logger) (*backup.Runner, *scheduler.Scheduler, error) {
	sources := make([]source.Source, 0, len(cfg.Sources))
	for _, entry := range cfg.Sources {
		var s source.Source
		var err error
		if entry.Type == "github" {
			s, err = githubsource.New(githubsource.Options{
				ID: entry.ID, Token: entry.Token, Affiliation: entry.Affiliation,
				IncludeForks: *entry.IncludeForks, IncludeArchived: *entry.IncludeArchived, Orgs: entry.Orgs,
				Include: entry.Include, Exclude: entry.Exclude, ExcludeOrgs: entry.ExcludeOrgs,
			})
		} else {
			s, err = giteasource.New(giteasource.Options{
				ID: entry.ID, BaseURL: entry.BaseURL, Token: entry.Token, Orgs: entry.Orgs, Filter: entry.Filter(),
			})
		}
		if err != nil {
			return nil, nil, err
		}
		sources = append(sources, s)
	}
	targets := make([]target.SyncTarget, 0, len(cfg.Targets))
	for _, entry := range cfg.Targets {
		var dest target.SyncTarget
		var err error
		switch entry.Type {
		case "rclone":
			dest, err = rclone.New(rclone.Options{
				ID: entry.ID, Mode: entry.Mode, Remote: entry.Remote, BackupDir: entry.BackupDir,
				ExtraFlags: entry.ExtraFlags, Timeout: entry.Timeout,
			})
		case "github":
			dest, err = githubtarget.New(githubtarget.Options{ID: entry.ID, Token: entry.Token, Owner: entry.TargetOwner, Visibility: entry.Visibility, Timeout: entry.Timeout}, git)
		case "gitlab":
			dest, err = gitlabtarget.New(gitlabtarget.Options{ID: entry.ID, BaseURL: entry.BaseURL, Token: entry.Token, Owner: entry.TargetOwner, Visibility: entry.Visibility, Timeout: entry.Timeout}, git)
		case "s3", "webdav", "gdrive", "onedrive", "dropbox", "aliyundrive":
			endpoint := entry.Endpoint
			if entry.Type == "webdav" {
				endpoint = entry.BaseURL
			}
			dest, err = rclone.NewManaged(rclone.Options{ID: entry.ID, Provider: entry.Type, Mode: entry.Mode, BackupDir: entry.BackupDir, ExtraFlags: entry.ExtraFlags, Timeout: entry.Timeout, Token: entry.Token, ClientID: entry.OAuthClientID, ClientSecret: entry.ClientSecret, Endpoint: endpoint, Region: entry.Region, AccessKey: entry.AccessKey, Username: entry.Username, Password: entry.Token, Bucket: entry.Bucket, RemotePath: entry.RemotePath})
		case "gitea", "forgejo":
			dest, err = giteatarget.New(giteatarget.Options{
				ID: entry.ID, BaseURL: entry.BaseURL, Token: entry.Token, Owner: entry.TargetOwner,
				Visibility: entry.Visibility, Timeout: entry.Timeout,
			}, git)
		default:
			return nil, nil, fmt.Errorf("target provider %q driver is unavailable", entry.Type)
		}
		if err != nil {
			return nil, nil, err
		}
		targets = append(targets, dest)
	}
	sched, err := scheduler.New(cfg.Schedule)
	if err != nil {
		return nil, nil, err
	}
	runner := backup.New(cfg, sources, git, store, logger, targets...)
	return runner, sched, nil
}

func newRuntimeManager(appCtx context.Context, configPath string, cfg config.Config, git *gitcmd.Client, store state.StateStore, logBuf *logbuf.Buffer, logger *slog.Logger) (*runtimeManager, error) {
	runner, sched, err := buildComponents(cfg, git, store, logger)
	if err != nil {
		return nil, err
	}
	return &runtimeManager{
		appCtx:     appCtx,
		configPath: configPath,
		cfg:        cfg,
		store:      store,
		git:        git,
		logBuf:     logBuf,
		logger:     logger,
		runner:     runner,
		sched:      sched,
		stopCron:   func() {},
	}, nil
}

func (m *runtimeManager) startSchedule() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopCron = m.sched.Start(m.appCtx, m, m.logger)
}

func (m *runtimeManager) stopSchedule() {
	m.mu.Lock()
	stop := m.stopCron
	m.stopCron = func() {}
	m.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (m *runtimeManager) Wait() {
	m.mu.RLock()
	r := m.runner
	m.mu.RUnlock()
	if r != nil {
		r.Wait()
	}
}

func (m *runtimeManager) Start(ctx context.Context, mode string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runner.Start(ctx, mode)
}

func (m *runtimeManager) Active() *backup.ActiveRun {
	m.mu.RLock()
	r := m.runner
	m.mu.RUnlock()
	return r.Active()
}

func (m *runtimeManager) Snapshot() (state.Snapshot, error) {
	m.mu.RLock()
	r := m.runner
	m.mu.RUnlock()
	return r.Snapshot()
}

func (m *runtimeManager) DeleteRepos(_ context.Context, keys []string, deleteFiles bool) (api.DeleteReposResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if active := m.runner.Active(); active != nil {
		return api.DeleteReposResult{}, &backup.ConflictError{RunID: active.ID, RetryAfter: 15}
	}

	keySet := make(map[string]bool, len(keys))
	for _, key := range keys {
		keySet[key] = true
	}
	orderedKeys := make([]string, 0, len(keySet))
	for key := range keySet {
		orderedKeys = append(orderedKeys, key)
	}
	sort.Strings(orderedKeys)
	removed := make([]state.Repository, 0, len(keySet))
	var result api.DeleteReposResult
	usedLocal := make(map[string]bool)
	usedWiki := make(map[string]bool)
	usedArchive := make(map[string]bool)
	if err := m.store.Update(func(s *state.Snapshot) {
		for _, key := range orderedKeys {
			repo, ok := s.Repos[key]
			if !ok {
				continue
			}
			removed = append(removed, repo)
			delete(s.Repos, key)
			result.Deleted++
		}
		for _, repo := range s.Repos {
			usedLocal[strings.ToLower(repo.LocalPath)] = true
			usedWiki[strings.ToLower(repo.WikiPath)] = true
			usedArchive[strings.ToLower(repo.ArchivePath)] = true
		}
	}); err != nil {
		return api.DeleteReposResult{}, err
	}

	if deleteFiles && result.Deleted > 0 {
		localSeen := make(map[string]bool)
		wikiSeen := make(map[string]bool)
		archiveSeen := make(map[string]bool)
		for _, repo := range removed {
			localKey := strings.ToLower(repo.LocalPath)
			if repo.LocalPath != "" && !localSeen[localKey] {
				localSeen[localKey] = true
				if usedLocal[localKey] {
					result.KeptSharedFiles++
				} else {
					if localPath, exists, safe := safeDeletePath(m.cfg.Backup.DataDir, "repos", repo.LocalPath, validLocalRepoPath); safe {
						if exists && removeRepositoryPath(localPath, m.logger) {
							result.DeletedFiles++
						}
						if metadataPath, exists, safe := safeDeletePath(m.cfg.Backup.DataDir, "metadata", metadataPathFor(repo.LocalPath), validMetadataPath); safe && exists {
							removeRepositoryPath(metadataPath, m.logger)
						}
					}
				}
			}

			wikiKey := strings.ToLower(repo.WikiPath)
			if repo.WikiPath != "" && !wikiSeen[wikiKey] {
				wikiSeen[wikiKey] = true
				if !usedWiki[wikiKey] && !usedLocal[wikiKey] {
					if wikiPath, exists, safe := safeDeletePath(m.cfg.Backup.DataDir, "repos", repo.WikiPath, validWikiRepoPath); safe && exists && removeRepositoryPath(wikiPath, m.logger) {
						result.DeletedFiles++
					}
				}
			}

			archiveKey := strings.ToLower(repo.ArchivePath)
			if repo.ArchivePath != "" && !archiveSeen[archiveKey] {
				archiveSeen[archiveKey] = true
				if !usedArchive[archiveKey] {
					if archivePath, exists, safe := safeDeletePath(m.cfg.Backup.DataDir, "archived", repo.ArchivePath, validArchivePath); safe && exists && removeRepositoryPath(archivePath, m.logger) {
						result.DeletedFiles++
					}
				}
			}
		}
	}

	if m.logger != nil {
		m.logger.Info("backup repository records deleted", "deleted", result.Deleted, "delete_files", deleteFiles, "deleted_files", result.DeletedFiles, "kept_shared_files", result.KeptSharedFiles)
	}
	return result, nil
}

func validLocalRepoPath(raw string) bool {
	parts := strings.Split(raw, "/")
	if len(parts) != 3 || !source.ValidSegment(parts[0]) || !source.ValidSegment(parts[1]) || !source.ValidSegment(parts[2]) {
		return false
	}
	base := strings.TrimSuffix(parts[2], ".git")
	return base != parts[2] && base != "" && !strings.HasPrefix(parts[2], ".")
}

func validWikiRepoPath(raw string) bool {
	if !validLocalRepoPath(raw) {
		return false
	}
	part := strings.Split(raw, "/")[2]
	base := strings.TrimSuffix(part, ".wiki.git")
	return base != part && base != ""
}

func validMetadataPath(raw string) bool {
	parts := strings.Split(raw, "/")
	return len(parts) == 3 && source.ValidSegment(parts[0]) && source.ValidSegment(parts[1]) && source.ValidSegment(parts[2])
}

func validArchivePath(raw string) bool {
	if raw == "" || filepath.IsAbs(raw) || strings.Contains(raw, "\\") {
		return false
	}
	parts := strings.Split(raw, "/")
	for _, part := range parts {
		if !source.ValidSegment(part) {
			return false
		}
	}
	return true
}

func metadataPathFor(localPath string) string {
	if !validLocalRepoPath(localPath) {
		return ""
	}
	parts := strings.Split(localPath, "/")
	parts[2] = strings.TrimSuffix(parts[2], ".git")
	return strings.Join(parts, "/")
}

// safeDeletePath validates containment and every existing component before a
// caller can pass the path to RemoveAll. Any symlink in the rooted path rejects
// the deletion, including a symlink at the target itself.
func safeDeletePath(dataDir, rootName, relative string, valid func(string) bool) (path string, exists, safe bool) {
	if !valid(relative) {
		return "", false, false
	}
	root, err := filepath.Abs(filepath.Join(dataDir, rootName))
	if err != nil {
		return "", false, false
	}
	full := filepath.Join(root, filepath.FromSlash(relative))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false, false
	}
	rootInfo, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return full, false, true
	}
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", false, false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, false
	}
	resolvedRoot, err = filepath.Abs(resolvedRoot)
	if err != nil {
		return "", false, false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	current := root
	for index, part := range parts {
		current = filepath.Join(current, filepath.FromSlash(part))
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return full, false, true
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", false, false
		}
		if index != len(parts)-1 && !info.IsDir() {
			return "", false, false
		}
	}
	resolvedFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", false, false
	}
	relResolved, err := filepath.Rel(resolvedRoot, resolvedFull)
	if err != nil || relResolved == "." || relResolved == ".." || strings.HasPrefix(relResolved, ".."+string(filepath.Separator)) || filepath.IsAbs(relResolved) {
		return "", false, false
	}
	return full, true, true
}

func removeRepositoryPath(path string, logger *slog.Logger) bool {
	if err := os.RemoveAll(path); err != nil {
		if logger != nil {
			logger.Warn("could not remove backup repository path", "path", path, "error", err)
		}
		return false
	}
	return true
}

func (m *runtimeManager) NextRun() *time.Time {
	m.mu.RLock()
	s := m.sched
	m.mu.RUnlock()
	return s.NextRun()
}

func (m *runtimeManager) Config() config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

func (m *runtimeManager) ConfigPath() string { return m.configPath }
func (m *runtimeManager) Writable() bool     { return config.IsWritable(m.configPath) }

func (m *runtimeManager) Apply(_ context.Context, next config.Config, secrets map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if active := m.runner.Active(); active != nil {
		return &backup.ConflictError{RunID: active.ID, RetryAfter: 30}
	}
	if !config.IsWritable(m.configPath) {
		return api.ErrReadOnlyConfig
	}
	if err := config.ValidateStruct(&next); err != nil {
		return err
	}

	// Build allowed secret keys from the validated next config.
	allowed := make(map[string]bool, len(next.Accounts)+len(next.Sources)+len(next.Targets)*2)
	for _, a := range next.Accounts {
		allowed["account:"+a.ID] = true
	}
	for _, s := range next.Sources {
		allowed["source:"+s.ID] = true
	}
	for _, t := range next.Targets {
		if t.Type != "rclone" {
			allowed["target:"+t.ID] = true
		}
		switch t.Type {
		case "gdrive", "onedrive", "dropbox", "aliyundrive":
			allowed["target:"+t.ID+":client_secret"] = true
		}
	}
	for key, val := range secrets {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			continue
		}
		if !allowed[key] {
			return fmt.Errorf("unknown secret key %q", key)
		}
		kind, rest, _ := strings.Cut(key, ":")
		if kind == "target" && strings.HasSuffix(rest, ":client_secret") {
			id := strings.TrimSuffix(rest, ":client_secret")
			if err := config.WriteManagedClientSecret(next.Backup.DataDir, id, trimmed); err != nil {
				return err
			}
			continue
		}
		id := rest
		if kind == "target" && strings.HasPrefix(trimmed, "oauth_ref:") {
			var found *config.Target
			for i := range next.Targets {
				if next.Targets[i].ID == id {
					found = &next.Targets[i]
					break
				}
			}
			if found == nil {
				return fmt.Errorf("unknown secret key %q", key)
			}
			bundle, e := api.ConsumeOAuthReference(strings.TrimPrefix(trimmed, "oauth_ref:"), found.Type)
			if e != nil {
				return e
			}
			trimmed = bundle.Token
			if bundle.ClientSecret != "" {
				if e := config.WriteManagedClientSecret(next.Backup.DataDir, id, bundle.ClientSecret); e != nil {
					return e
				}
			}
		}
		var writeErr error
		if kind == "target" {
			for _, t := range next.Targets {
				if t.ID == id {
					writeErr = config.WriteTargetSecret(next.Backup.DataDir, t, trimmed)
					break
				}
			}
		} else {
			writeErr = config.WriteManagedSecret(next.Backup.DataDir, kind, id, trimmed)
		}
		if writeErr != nil {
			return writeErr
		}
	}
	oldSources, oldAccounts, oldTargets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, a := range m.cfg.Accounts {
		oldAccounts[a.ID] = true
	}
	for _, s := range m.cfg.Sources {
		oldSources[s.ID] = true
	}
	for _, t := range m.cfg.Targets {
		oldTargets[t.ID] = true
	}

	if err := config.ValidateAndResolve(&next); err != nil {
		return err
	}
	newRunner, newSched, err := buildComponents(next, m.git, m.store, m.logger)
	if err != nil {
		return err
	}
	if err := config.SaveAtomic(m.configPath, next); err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}
	newSources, newAccounts, newTargets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, a := range next.Accounts {
		newAccounts[a.ID] = true
	}
	for _, s := range next.Sources {
		newSources[s.ID] = true
	}
	for _, t := range next.Targets {
		newTargets[t.ID] = true
	}
	cleanupRemovedSecrets(next.Backup.DataDir, oldSources, newSources, oldAccounts, newAccounts)
	for id := range oldTargets {
		if !newTargets[id] {
			_ = config.DeleteManagedSecret(next.Backup.DataDir, "target", id)
		}
	}

	// Hot-reload runner, redactor, and scheduler (never re-trigger run_on_startup on hot reload).
	if m.stopCron != nil {
		m.stopCron()
	}
	m.cfg = next
	m.runner = newRunner
	m.sched = newSched
	if m.logBuf != nil {
		m.logBuf.SetRedactor(logbuf.NewRedactor(next))
	}
	hotSchedule := next.Schedule
	hotSchedule.RunOnStartup = false
	if hotSched, err := scheduler.New(hotSchedule); err == nil {
		m.sched = hotSched
		m.stopCron = hotSched.Start(m.appCtx, m, m.logger)
	} else {
		m.stopCron = func() {}
	}
	m.logger.Info("configuration updated and hot-reloaded", "sources", len(next.Sources), "targets", len(next.Targets))
	return nil
}

func cleanupRemovedSecrets(dataDir string, oldSources, newSources, oldAccounts, newAccounts map[string]bool) {
	for id := range oldSources {
		if !newSources[id] && !newAccounts[id] {
			_ = config.DeleteManagedSecret(dataDir, "source", id)
		}
	}
	for id := range oldAccounts {
		if !newAccounts[id] {
			_ = config.DeleteManagedSecret(dataDir, "account", id)
			if !newSources[id] {
				_ = config.DeleteManagedSecret(dataDir, "source", id)
			}
		}
	}
}

func (m *runtimeManager) ProbeTarget(ctx context.Context, req api.TargetProbeRequest) (api.TargetProbeResult, error) {
	t := config.Target{ID: req.ID, Type: req.Type, BaseURL: req.BaseURL, TargetOwner: req.TargetOwner, Visibility: req.Visibility, TokenEnv: req.TokenEnv, Mode: req.Mode, Remote: req.Remote, BackupDir: req.BackupDir, ExtraFlags: req.ExtraFlags, RemotePath: req.RemotePath, Endpoint: req.Endpoint, Bucket: req.Bucket, Region: req.Region, AccessKey: req.AccessKey, Username: req.Username, OAuthClientID: req.OAuthClientID, Token: req.Token, ClientSecret: req.ClientSecret}
	if t.Type != "rclone" {
		m.mu.RLock()
		for _, cur := range m.cfg.Targets {
			if cur.ID == t.ID {
				if t.Token == "" {
					t.Token = cur.Token
				}
				if t.ClientSecret == "" {
					t.ClientSecret = cur.ClientSecret
				}
				break
			}
		}
		dataDir := m.cfg.Backup.DataDir
		m.mu.RUnlock()
		if t.Token == "" {
			val, _, err := config.ReadTargetSecret(dataDir, &t)
			if err != nil {
				return api.TargetProbeResult{}, err
			}
			t.Token = val
		}
		if t.ClientSecret == "" && t.OAuthClientID != "" {
			if cs, _, err := config.ReadClientSecret(dataDir, t.ID, t.Type, t.TokenEnv); err == nil {
				t.ClientSecret = cs
			}
		}
	}
	var prober target.Prober
	var err error
	switch t.Type {
	case "rclone":
		var d *rclone.Target
		d, err = rclone.New(rclone.Options{ID: t.ID, Mode: t.Mode, Remote: t.Remote, BackupDir: t.BackupDir, ExtraFlags: t.ExtraFlags})
		prober = d
	case "github":
		var d *githubtarget.Target
		d, err = githubtarget.New(githubtarget.Options{ID: t.ID, Token: t.Token, Owner: t.TargetOwner, Visibility: t.Visibility}, m.git)
		prober = d
	case "gitlab":
		var d *gitlabtarget.Target
		d, err = gitlabtarget.New(gitlabtarget.Options{ID: t.ID, BaseURL: t.BaseURL, Token: t.Token, Owner: t.TargetOwner, Visibility: t.Visibility}, m.git)
		prober = d
	case "gitea", "forgejo":
		var d *giteatarget.Target
		d, err = giteatarget.New(giteatarget.Options{ID: t.ID, BaseURL: t.BaseURL, Token: t.Token, Owner: t.TargetOwner, Visibility: t.Visibility}, m.git)
		prober = d
	case "s3", "webdav", "gdrive", "onedrive", "dropbox", "aliyundrive":
		var d *rclone.Target
		endpoint := t.Endpoint
		if t.Type == "webdav" {
			endpoint = t.BaseURL
		}
		d, err = rclone.NewManaged(rclone.Options{ID: t.ID, Provider: t.Type, Mode: t.Mode, BackupDir: t.BackupDir, ExtraFlags: t.ExtraFlags, Token: t.Token, ClientID: t.OAuthClientID, ClientSecret: t.ClientSecret, Endpoint: endpoint, Region: t.Region, AccessKey: t.AccessKey, Username: t.Username, Password: t.Token, Bucket: t.Bucket, RemotePath: t.RemotePath})
		prober = d
	default:
		return api.TargetProbeResult{}, errors.New("target probe is not supported for this provider")
	}
	if err != nil {
		return api.TargetProbeResult{}, err
	}
	res, err := prober.Probe(ctx)
	return api.TargetProbeResult{OK: res.OK, Account: res.Account, Message: res.Message}, err
}

func (m *runtimeManager) ProbeSource(ctx context.Context, req api.ProbeRequest) (api.ProbeResult, error) {
	srcType := strings.TrimSpace(req.Type)
	if srcType != "github" && srcType != "gitea" && srcType != "forgejo" {
		return api.ProbeResult{}, errors.New("type must be github, gitea or forgejo")
	}

	m.mu.RLock()
	curCfg := m.cfg
	m.mu.RUnlock()

	token := strings.TrimSpace(req.Token)
	accountID := strings.TrimSpace(req.AccountID)
	if accountID == "" && req.SourceID != "" {
		for _, s := range curCfg.Sources {
			if s.ID == req.SourceID && s.AccountID != "" {
				accountID = s.AccountID
				break
			}
		}
	}
	if token == "" {
		for _, a := range curCfg.Accounts {
			if a.ID == accountID || (accountID == "" && a.ID == req.SourceID) {
				accountID = a.ID
				token = a.Token
				break
			}
		}
	}
	if token == "" && req.SourceID != "" {
		for _, s := range curCfg.Sources {
			if s.ID == req.SourceID && s.Token != "" {
				token = s.Token
				break
			}
		}
	}
	if token == "" {
		envName := strings.TrimSpace(req.TokenEnv)
		if envName == "" {
			if srcType == "github" {
				envName = "GITHUB_TOKEN"
			} else {
				envName = "GITEA_TOKEN"
			}
		}
		if strings.EqualFold(envName, "API_TOKEN") {
			return api.ProbeResult{}, errors.New("API_TOKEN cannot be used as a source credential")
		}
		kind, id := "source", req.SourceID
		if accountID != "" {
			kind, id = "account", accountID
		}
		resolved, _, err := config.ReadTokenWithSource(curCfg.Backup.DataDir, kind, id, "")
		if resolved == "" && kind == "account" {
			resolved, _, err = config.ReadTokenWithSource(curCfg.Backup.DataDir, "source", id, "")
		}
		if resolved == "" {
			resolved, _, err = config.ReadTokenWithSource("", "source", "", envName)
		}
		if err != nil {
			return api.ProbeResult{}, err
		}
		token = resolved
	}
	if token == "" {
		return api.ProbeResult{}, errors.New("no token provided or configured for this source")
	}

	includeForks := req.IncludeForks == nil || *req.IncludeForks
	includeArchived := req.IncludeArchived == nil || *req.IncludeArchived

	var (
		src        source.Source
		lookupUser func(context.Context) (string, string, string, error)
		username   string
		email      string
		name       string
	)
	if srcType == "github" {
		aff := strings.TrimSpace(req.Affiliation)
		if aff == "" {
			aff = "owner"
		}
		ghSrc, ghErr := githubsource.New(githubsource.Options{
			ID:              "probe",
			Token:           token,
			Affiliation:     aff,
			Orgs:            req.Orgs,
			IncludeForks:    includeForks,
			IncludeArchived: includeArchived,
		})
		if ghErr != nil {
			return api.ProbeResult{}, ghErr
		}
		src = ghSrc
		lookupUser = ghSrc.CurrentUser
	} else {
		gtSrc, gtErr := giteasource.New(giteasource.Options{
			ID:      "probe",
			BaseURL: strings.TrimSpace(req.BaseURL),
			Token:   token,
			Orgs:    req.Orgs,
			Filter:  source.Filter{IncludeForks: includeForks, IncludeArchived: includeArchived},
		})
		if gtErr != nil {
			return api.ProbeResult{}, gtErr
		}
		src = gtSrc
		lookupUser = gtSrc.CurrentUser
	}

	repos, err := src.List(ctx)
	if err != nil {
		return api.ProbeResult{}, err
	}
	if lookupUser != nil {
		if u, em, nm, uErr := lookupUser(ctx); uErr == nil {
			username, email, name = u, em, nm
		}
	}
	out := make([]api.ProbeRepo, 0, len(repos))
	ownerCounts := make(map[string]int)
	for _, r := range repos {
		var pushed *time.Time
		if !r.PushedAt.IsZero() {
			t := r.PushedAt
			pushed = &t
		}
		if r.Owner != "" {
			ownerCounts[r.Owner]++
		}
		out = append(out, api.ProbeRepo{
			ID:          r.ID,
			Owner:       r.Owner,
			Name:        r.Name,
			FullName:    r.FullName,
			Private:     r.Private,
			Fork:        r.Fork,
			Archived:    r.Archived,
			HasWiki:     r.HasWiki,
			Description: r.Description,
			PushedAt:    pushed,
		})
	}
	if username == "" && len(ownerCounts) > 0 {
		var bestOwner string
		var bestCount int
		for owner, c := range ownerCounts {
			if c > bestCount || (c == bestCount && (bestOwner == "" || owner < bestOwner)) {
				bestOwner, bestCount = owner, c
			}
		}
		username = bestOwner
	}

	var acct *api.ProbeAccount
	if username != "" || email != "" || name != "" {
		acct = &api.ProbeAccount{Username: username, Email: email, Name: name}
		if m.store != nil {
			ids := make([]string, 0, 2)
			knownAccount, knownSource := false, false
			for _, a := range curCfg.Accounts {
				if a.ID == accountID && accountID != "" {
					knownAccount = true
				}
			}
			for _, s := range curCfg.Sources {
				if s.ID == req.SourceID && req.SourceID != "" {
					knownSource = true
				}
				if accountID == "" && s.AccountID == "" && s.ID == req.SourceID {
					accountID = s.ID
					knownAccount = true
				}
			}
			if knownAccount {
				ids = append(ids, accountID)
			}
			if knownSource {
				ids = append(ids, req.SourceID)
			}
			if len(ids) != 0 {
				_ = m.store.Update(func(s *state.Snapshot) {
					if s.SourceAccounts == nil {
						s.SourceAccounts = make(map[string]state.SourceAccount)
					}
					for _, sourceID := range ids {
						prev := s.SourceAccounts[sourceID]
						if username != "" {
							prev.Username = username
						}
						if email != "" {
							prev.Email = email
						}
						if name != "" {
							prev.Name = name
						}
						prev.UpdatedAt = time.Now().UTC()
						s.SourceAccounts[sourceID] = prev
					}
				})
			}
		}
	}
	return api.ProbeResult{Repos: out, Account: acct}, nil
}
