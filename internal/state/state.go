// Package state stores backup progress independently of the runner and HTTP API.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/atomicfile"
)

const SchemaVersion = 1
const HistoryLimit = 20

type StateStore interface {
	Snapshot() (Snapshot, error)
	Update(func(*Snapshot)) error
}

type Snapshot struct {
	SchemaVersion  int                      `json:"schema_version"`
	LastRun        *Run                     `json:"last_run"`
	RecentRuns     []Run                    `json:"recent_runs"`
	Repos          map[string]Repository    `json:"repos"`
	TargetCounts   map[string]int           `json:"target_counts,omitempty"`
	TargetStates   map[string]TargetState   `json:"target_states,omitempty"`
	SourceAccounts map[string]SourceAccount `json:"source_accounts,omitempty"`
}

type TargetState struct {
	LastSyncedAt    *time.Time `json:"last_synced_at,omitempty"`
	LastSyncedCount int        `json:"last_synced_count"`
	LastStatus      string     `json:"last_status,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
}

type SourceAccount struct {
	Username  string    `json:"username,omitempty"`
	Email     string    `json:"email,omitempty"`
	Name      string    `json:"name,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

type Run struct {
	ID         string     `json:"run_id"`
	Mode       string     `json:"mode"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Summary    Summary    `json:"summary"`
	Error      string     `json:"error,omitempty"`
}

type Summary struct {
	Total   int `json:"total"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
	Empty   int `json:"empty"`
	Failed  int `json:"failed"`
}

type Repository struct {
	SourceID            string     `json:"source_id"`
	Host                string     `json:"host"`
	Namespace           string     `json:"namespace,omitempty"`
	RepoID              string     `json:"repo_id"`
	FullName            string     `json:"full_name"`
	Private             bool       `json:"private"`
	LocalPath           string     `json:"local_path"`
	PushedAt            *time.Time `json:"pushed_at"`
	LastFullFetchAt     *time.Time `json:"last_full_fetch_at"`
	LastSuccessAt       *time.Time `json:"last_success_at"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastError           string     `json:"last_error"`
	Status              string     `json:"status"`
	LFSFetched          bool       `json:"lfs_fetched,omitempty"`
	SnapshotFallback    bool       `json:"snapshot_fallback,omitempty"`
	WikiPath            string     `json:"wiki_path,omitempty"`
	ArchivePath         string     `json:"archive_path,omitempty"`
}

func Key(sourceID, repoID string) string { return sourceID + ":" + repoID }

type JSONStore struct {
	path string
	mu   sync.RWMutex
}

func NewJSONStore(dataDir string) *JSONStore {
	return &JSONStore{path: filepath.Join(dataDir, "backup_state.json")}
}

func (s *JSONStore) Snapshot() (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.load()
}

// Update serializes each read/modify/write. The runner's flock excludes other
// processes while mutations are in progress. Readers can see either snapshot.
func (s *JSONStore) Update(update func(*Snapshot)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	update(&data)
	if len(data.RecentRuns) > HistoryLimit {
		data.RecentRuns = data.RecentRuns[:HistoryLimit]
	}
	return atomicfile.WriteJSON(s.path, data)
}

func (s *JSONStore) load() (Snapshot, error) {
	data := Snapshot{
		SchemaVersion:  SchemaVersion,
		RecentRuns:     []Run{},
		Repos:          make(map[string]Repository),
		TargetCounts:   make(map[string]int),
		TargetStates:   make(map[string]TargetState),
		SourceAccounts: make(map[string]SourceAccount),
	}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return data, nil
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("read backup state: %w", err)
	}
	// Require an explicit version for an existing state file.
	data.SchemaVersion = 0
	if err := json.Unmarshal(raw, &data); err != nil {
		return Snapshot{}, fmt.Errorf("invalid backup state JSON: %w", err)
	}
	if data.SchemaVersion != SchemaVersion {
		return Snapshot{}, fmt.Errorf("unsupported backup state schema version %d", data.SchemaVersion)
	}
	if data.TargetCounts == nil {
		data.TargetCounts = make(map[string]int)
	}
	if data.SourceAccounts == nil {
		data.SourceAccounts = make(map[string]SourceAccount)
	}
	if data.TargetStates == nil {
		data.TargetStates = make(map[string]TargetState)
	}
	if data.Repos == nil {
		data.Repos = make(map[string]Repository)
	}
	if data.RecentRuns == nil {
		data.RecentRuns = []Run{}
	}
	return data, nil
}
