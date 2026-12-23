package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRepositorySnapshotFallbackJSON(t *testing.T) {
	record := Repository{SnapshotFallback: true}
	raw, err := json.Marshal(record)
	if err != nil || !bytes.Contains(raw, []byte(`"snapshot_fallback":true`)) {
		t.Fatalf("snapshot fallback was not serialized: %s, %v", raw, err)
	}
	var decoded Repository
	if err := json.Unmarshal(raw, &decoded); err != nil || !decoded.SnapshotFallback {
		t.Fatalf("snapshot fallback was not restored: %+v, %v", decoded, err)
	}
}

func TestStateAtomicUpdatesUnderConcurrency(t *testing.T) {
	dir := t.TempDir()
	store := NewJSONStore(dir)
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprint(i)
			if err := store.Update(func(s *Snapshot) {
				s.Repos[Key("source", id)] = Repository{RepoID: id}
				s.RecentRuns = append([]Run{{ID: id}}, s.RecentRuns...)
			}); err != nil {
				t.Error(err)
			}
			if _, err := NewJSONStore(dir).Snapshot(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	snap, err := store.Snapshot()
	if err != nil || len(snap.Repos) != 30 || len(snap.RecentRuns) != HistoryLimit || snap.SchemaVersion != SchemaVersion {
		t.Fatalf("state mismatch: %+v %v", snap, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "backup_state.json" {
		t.Fatalf("unexpected state files: %v %v", files, err)
	}
	stat, err := files[0].Info()
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatalf("state file mode: %v %v", stat, err)
	}
	delete(snap.Repos, "source:0")
	next, err := store.Snapshot()
	if err != nil || len(next.Repos) != 30 {
		t.Fatal("snapshot modified the store", err)
	}
}

func TestPreserveUnsupportedOrCorruptState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup_state.json")
	for _, raw := range []string{`{"schema_version":99}`, `{"repos":{}}`, `{bad JSON`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := NewJSONStore(dir).Update(func(*Snapshot) { t.Error("updated invalid state") }); err == nil {
			t.Fatal("accepted invalid state")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != raw {
			t.Fatal("modified invalid state", err)
		}
	}
}
