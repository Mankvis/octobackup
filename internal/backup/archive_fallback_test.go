package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/source"
	githubsource "github.com/Mankvis/octobackup/internal/source/github"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/target"
)

func makeTarGz(t *testing.T, entries []struct {
	name     string
	typeflag byte
	mode     int64
	data     string
}) []byte {
	t.Helper()
	var output bytes.Buffer
	gz := gzip.NewWriter(&output)
	writer := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Typeflag: entry.typeflag, Mode: entry.mode, Size: int64(len(entry.data))}
		if entry.typeflag == tar.TypeDir || entry.typeflag == tar.TypeSymlink {
			header.Size = 0
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if entry.typeflag == tar.TypeReg {
			if _, err := io.WriteString(writer, entry.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestArchiveSnapshotFallbackEndToEnd(t *testing.T) {
	archive := makeTarGz(t, []struct {
		name     string
		typeflag byte
		mode     int64
		data     string
	}{
		{name: "alice-blocked-deadbeef/", typeflag: tar.TypeDir, mode: 0755},
		{name: "alice-blocked-deadbeef/README.md", typeflag: tar.TypeReg, mode: 0644, data: "downloaded from GitHub archive\n"},
		{name: "alice-blocked-deadbeef/bin/run.sh", typeflag: tar.TypeReg, mode: 0755, data: "#!/bin/sh\necho safe\n"},
	})
	pushedAt := time.Date(2026, 12, 22, 2, 3, 4, 0, time.UTC)
	var gitRequests, archiveRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/user/repos":
			if req.Header.Get("Authorization") != "Bearer fixture-pat" {
				t.Errorf("discovery Authorization = %q", req.Header.Get("Authorization"))
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": 42, "name": "blocked", "owner": map[string]string{"login": "alice"},
				"clone_url": "http://" + req.Host + "/alice/blocked.git", "default_branch": "main", "pushed_at": pushedAt,
				"has_downloads": true,
			}})
		case "/repos/alice/blocked/tarball/main":
			if req.Header.Get("Authorization") != "Bearer fixture-pat" {
				t.Errorf("archive API Authorization = %q", req.Header.Get("Authorization"))
			}
			http.Redirect(w, req, "/signed-archive?token=must-not-leak", http.StatusFound)
		case "/signed-archive":
			archiveRequests.Add(1)
			if req.Header.Get("Authorization") != "" {
				t.Errorf("signed archive Authorization = %q", req.Header.Get("Authorization"))
			}
			_, _ = w.Write(archive)
		case "/alice/blocked.git/info/refs":
			gitRequests.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "Repository 'alice/blocked' is disabled")
		default:
			if strings.HasPrefix(req.URL.Path, "/alice/blocked.git/") {
				gitRequests.Add(1)
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, "Repository 'alice/blocked' is disabled")
				return
			}
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			http.NotFound(w, req)
		}
	}))
	defer srv.Close()
	sourceClient, err := githubsource.New(githubsource.Options{ID: "main", Token: "fixture-pat", BaseURL: srv.URL, IncludeForks: true, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.Backup.SkipUnchanged = true
	cfg.Sources = []config.Source{{ID: "main", Targets: []string{"offsite"}, IncludeLFS: true}}
	store := state.NewJSONStore(cfg.Backup.DataDir)
	var targetCalls atomic.Int32
	dest := targetFunc{id: "offsite", sync: func(_ context.Context, batch target.Batch) (int, error) {
		targetCalls.Add(1)
		if len(batch.Repositories) != 1 {
			return 0, fmt.Errorf("target received %d repositories", len(batch.Repositories))
		}
		dir := filepath.Join(batch.DataDir, "repos", filepath.FromSlash(batch.Repositories[0].LocalPath))
		clonePath := filepath.Join(t.TempDir(), "clone")
		command := exec.Command("git", "clone", "--", dir, clonePath)
		if output, err := command.CombinedOutput(); err != nil {
			return 0, fmt.Errorf("clone distributed fallback: %v: %s", err, output)
		}
		contents, err := os.ReadFile(filepath.Join(clonePath, "README.md"))
		want := "downloaded from GitHub archive\n"
		if archiveRequests.Load() > 1 {
			want = "updated archive snapshot\n"
		}
		if err != nil || string(contents) != want {
			return 0, fmt.Errorf("distributed README = %q, %v", contents, err)
		}
		return 1, nil
	}}
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logOutput, nil))
	runner := New(cfg, []source.Source{sourceClient}, gitcmd.New(), store, logger, dest)
	if err := runner.Run(context.Background(), Incremental); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	record := snapshot.Repos["main:42"]
	if !record.SnapshotFallback || record.Status != "updated" || record.LFSFetched || record.LastFullFetchAt == nil || record.PushedAt == nil {
		t.Fatalf("fallback state: %+v", record)
	}
	if archiveRequests.Load() != 1 || gitRequests.Load() == 0 || targetCalls.Load() != 1 {
		t.Fatalf("requests: Git=%d archive=%d target=%d", gitRequests.Load(), archiveRequests.Load(), targetCalls.Load())
	}
	if !strings.Contains(logOutput.String(), "repository backed up via archive snapshot fallback") || strings.Contains(logOutput.String(), "must-not-leak") {
		t.Fatalf("fallback log missing or signed URL leaked: %s", logOutput.String())
	}

	beforeGit, beforeArchive := gitRequests.Load(), archiveRequests.Load()
	if err := runner.Run(context.Background(), Incremental); err != nil {
		t.Fatal(err)
	}
	snapshot, err = store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.LastRun.Summary.Skipped != 1 || gitRequests.Load() != beforeGit || archiveRequests.Load() != beforeArchive {
		t.Fatalf("unchanged fallback was not skipped: summary=%+v Git=%d/%d archive=%d/%d", snapshot.LastRun.Summary, gitRequests.Load(), beforeGit, archiveRequests.Load(), beforeArchive)
	}
	localBare := filepath.Join(cfg.Backup.DataDir, "repos", filepath.FromSlash(record.LocalPath))
	previousSnapshot := git(t, "--git-dir", localBare, "rev-parse", "refs/heads/main")
	archive = makeTarGz(t, []struct {
		name     string
		typeflag byte
		mode     int64
		data     string
	}{
		{name: "alice-blocked-deadbeef/", typeflag: tar.TypeDir, mode: 0755},
		{name: "alice-blocked-deadbeef/README.md", typeflag: tar.TypeReg, mode: 0644, data: "updated archive snapshot\n"},
		{name: "alice-blocked-deadbeef/bin/run.sh", typeflag: tar.TypeReg, mode: 0755, data: "#!/bin/sh\necho safe\n"},
	})
	pushedAt = pushedAt.Add(time.Hour)
	if err := runner.Run(context.Background(), Incremental); err != nil {
		t.Fatal(err)
	}
	currentSnapshot := git(t, "--git-dir", localBare, "rev-parse", "refs/heads/main")
	if currentSnapshot == previousSnapshot || archiveRequests.Load() != beforeArchive+1 {
		t.Fatalf("changed repository was not refreshed: previous=%s current=%s archives=%d", previousSnapshot, currentSnapshot, archiveRequests.Load())
	}
	if _, err := exec.Command("git", "--git-dir", localBare, "cat-file", "-e", previousSnapshot+"^{commit}").CombinedOutput(); err != nil {
		t.Fatalf("prior snapshot object was not retained: %v", err)
	}
}

func TestExtractSafeArchiveRejectsMaliciousEntriesAndLinks(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	if err := os.Mkdir(workDir, 0700); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "malicious.tar.gz")
	archive := makeTarGz(t, []struct {
		name     string
		typeflag byte
		mode     int64
		data     string
	}{
		{name: "bundle/README.md", typeflag: tar.TypeReg, mode: 0644, data: "safe"},
		{name: "../escape", typeflag: tar.TypeReg, mode: 0644, data: "outside"},
		{name: "/etc/passwd", typeflag: tar.TypeReg, mode: 0644, data: "outside"},
		{name: "bundle/.git/config", typeflag: tar.TypeReg, mode: 0644, data: "[core]\nhooksPath=../../outside\n"},
		{name: "bundle/.GIT/hooks/post-checkout", typeflag: tar.TypeReg, mode: 0755, data: "touch injected"},
		{name: "bundle/linked", typeflag: tar.TypeSymlink, mode: 0777, data: "../../outside"},
		{name: "bundle/linked/payload", typeflag: tar.TypeReg, mode: 0644, data: "safe from symlink traversal"},
	})
	if err := os.WriteFile(archivePath, archive, 0600); err != nil {
		t.Fatal(err)
	}
	count, err := extractSafeArchive(archivePath, workDir)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("extracted file count = %d, want 2", count)
	}
	for _, path := range []string{"README.md", "linked/payload"} {
		if _, err := os.Stat(filepath.Join(workDir, path)); err != nil {
			t.Fatalf("safe file %s missing: %v", path, err)
		}
	}
	for _, path := range []string{".git", "linked"} {
		info, err := os.Lstat(filepath.Join(workDir, path))
		if path == ".git" && err == nil {
			t.Fatalf("unsafe entry %s was extracted", path)
		}
		if path == "linked" && err == nil && info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("unsafe symlink %s was extracted", path)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "escape")); !os.IsNotExist(err) {
		t.Fatalf("path escaped extraction directory: %v", err)
	}
	info, err := os.Stat(filepath.Join(workDir, "README.md"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("safe file permissions = %v, %v", info, err)
	}
}
