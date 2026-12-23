package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/Mankvis/octobackup/internal/source"
)

const (
	maxArchiveEntries    = 100_000
	maxArchiveExpanded   = int64(1 << 30)
	maxArchiveCompressed = int64(512 << 20)
)

var archiveGitDiagnostic = regexp.MustCompile(`(?i)(?:https?://)[^\s"']+`)

type cappedWriter struct {
	writer io.Writer
	limit  int64
	wrote  int64
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.limit-w.wrote {
		return 0, errors.New("archive exceeds size limit")
	}
	n, err := w.writer.Write(p)
	w.wrote += int64(n)
	return n, err
}

// pullArchiveFallback replaces or updates a bare repository from a safe source archive.
func (r *Runner) pullArchiveFallback(ctx context.Context, dir string, job task) (empty bool, err error) {
	if job.archive == nil {
		return false, errors.New("archive source unavailable")
	}
	tmpDir, err := os.MkdirTemp(filepath.Dir(dir), ".archive-fallback-")
	if err != nil {
		return false, fmt.Errorf("create archive fallback staging directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	if err := os.Chmod(tmpDir, 0700); err != nil {
		return false, err
	}
	archivePath := filepath.Join(tmpDir, "repository.tar.gz")
	archiveFile, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, fmt.Errorf("create repository archive file: %w", err)
	}
	limited := &cappedWriter{writer: archiveFile, limit: maxArchiveCompressed}
	downloadErr := job.archive.DownloadArchive(ctx, job.repo, limited)
	closeErr := archiveFile.Close()
	if downloadErr != nil || closeErr != nil {
		return false, errors.Join(downloadErr, closeErr)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	workDir := filepath.Join(tmpDir, "work")
	if err := os.Mkdir(workDir, 0700); err != nil {
		return false, err
	}
	fileCount, err := extractSafeArchive(archivePath, workDir)
	if err != nil {
		return false, err
	}
	branch := archiveBranch(ctx, tmpDir, job.repo.DefaultBranch)
	if err := runArchiveGit(ctx, tmpDir, "-C", workDir, "init", "-b", branch); err != nil {
		return false, fmt.Errorf("initialize archive snapshot repository: %w", err)
	}
	if fileCount > 0 {
		if err := runArchiveGit(ctx, tmpDir, "-C", workDir, "add", "-A"); err != nil {
			return false, fmt.Errorf("stage archive snapshot: %w", err)
		}
	}
	commitArgs := []string{"-C", workDir, "-c", "user.name=octobackup", "-c", "user.email=octobackup@local", "commit", "--no-gpg-sign", "-m", "Archive snapshot fallback (Git transport unavailable on remote)"}
	if fileCount == 0 {
		commitArgs = append(commitArgs, "--allow-empty")
	}
	if err := runArchiveGit(ctx, tmpDir, commitArgs...); err != nil {
		return false, fmt.Errorf("commit archive snapshot: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	if info, statErr := os.Lstat(dir); errors.Is(statErr, os.ErrNotExist) {
		stageBare := filepath.Join(tmpDir, "snapshot.git")
		if err := runArchiveGit(ctx, tmpDir, "clone", "--bare", workDir, stageBare); err != nil {
			return false, fmt.Errorf("create bare archive snapshot: %w", err)
		}
		if err := configureSnapshotBare(ctx, tmpDir, stageBare, job.repo.CloneURL); err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := os.Rename(stageBare, dir); err != nil {
			return false, fmt.Errorf("install bare archive snapshot: %w", err)
		}
	} else if statErr != nil {
		return false, fmt.Errorf("inspect repository backup path: %w", statErr)
	} else {
		if !info.IsDir() || !archiveBareRepository(ctx, tmpDir, dir) {
			return false, errors.New("existing repository backup is not a bare Git repository")
		}
		if err := configureSnapshotBare(ctx, tmpDir, dir, job.repo.CloneURL); err != nil {
			return false, err
		}
		ref := "refs/heads/" + branch
		if err := runArchiveGit(ctx, tmpDir, "--git-dir", dir, "fetch", "--force", workDir, "+"+ref+":"+ref); err != nil {
			return false, fmt.Errorf("update bare repository from archive snapshot: %w", err)
		}
		if err := runArchiveGit(ctx, tmpDir, "--git-dir", dir, "symbolic-ref", "HEAD", ref); err != nil {
			return false, fmt.Errorf("set archive snapshot default branch: %w", err)
		}
	}
	if !r.git.Usable(ctx, dir) {
		return false, errors.New("archive snapshot did not produce a usable bare Git repository")
	}
	return fileCount == 0, nil
}

func archiveBranch(ctx context.Context, home, branch string) string {
	if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, "\x00\r\n") {
		return "main"
	}
	command := exec.CommandContext(ctx, "git", "check-ref-format", "refs/heads/"+branch)
	command.Env = archiveGitEnv(home)
	if err := command.Run(); err != nil {
		return "main"
	}
	return branch
}

func archiveGitEnv(home string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"LC_ALL=C",
	}
}

func runArchiveGit(ctx context.Context, home string, args ...string) error {
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)
	command := exec.CommandContext(ctx, "git", args...)
	command.Env = archiveGitEnv(home)
	if output, err := command.CombinedOutput(); err != nil {
		diagnostic := archiveGitDiagnostic.ReplaceAllString(strings.TrimSpace(string(output)), "[remote URL redacted]")
		return fmt.Errorf("git archive snapshot command failed: %s", diagnostic)
	}
	return nil
}

func configureSnapshotBare(ctx context.Context, home, dir, cloneURL string) error {
	remote, err := source.CleanURL(cloneURL)
	if err != nil {
		return errors.New("repository has an invalid credential-free clone URL")
	}
	if err := runArchiveGit(ctx, home, "--git-dir", dir, "config", "--local", "gc.pruneExpire", "never"); err != nil {
		return fmt.Errorf("configure archive snapshot retention: %w", err)
	}
	if err := runArchiveGit(ctx, home, "--git-dir", dir, "config", "--local", "--replace-all", "remote.origin.url", remote.String()); err != nil {
		return fmt.Errorf("configure archive snapshot origin: %w", err)
	}
	return nil
}

func archiveBareRepository(ctx context.Context, home, dir string) bool {
	command := exec.CommandContext(ctx, "git", "-c", "core.hooksPath="+os.DevNull, "--git-dir", dir, "rev-parse", "--is-bare-repository")
	command.Env = archiveGitEnv(home)
	output, err := command.Output()
	return err == nil && strings.TrimSpace(string(output)) == "true"
}

type archiveEntry struct {
	header *tar.Header
	name   string
}

func extractSafeArchive(archivePath, workDir string) (int, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return 0, fmt.Errorf("open repository archive: %w", err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return 0, errors.New("repository archive is not a valid gzip stream")
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	var entries []archiveEntry
	root := ""
	rootConsistent := true
	var expanded int64
	var seen int
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, errors.New("repository archive contains an invalid tar stream")
		}
		seen++
		if seen > maxArchiveEntries {
			return 0, errors.New("repository archive exceeds entry limit")
		}
		if header.Size < 0 || header.Size > maxArchiveExpanded-expanded {
			return 0, errors.New("repository archive exceeds uncompressed size limit")
		}
		expanded += header.Size
		name, safe := safeArchiveName(header.Name)
		if !safe || (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir) {
			continue
		}
		segments := strings.Split(name, "/")
		if root == "" {
			root = segments[0]
		} else if root != segments[0] {
			rootConsistent = false
		}
		headerCopy := *header
		entries = append(entries, archiveEntry{header: &headerCopy, name: name})
	}
	stripRoot := rootConsistent && root != ""
	if stripRoot {
		for _, entry := range entries {
			if !strings.Contains(entry.name, "/") && entry.header.Typeflag != tar.TypeDir {
				stripRoot = false
				break
			}
		}
	}
	// The tar reader is forward-only, so reopen it for extraction.
	if err := gz.Close(); err != nil {
		return 0, errors.New("close repository archive")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	gz, err = gzip.NewReader(file)
	if err != nil {
		return 0, errors.New("repository archive is not a valid gzip stream")
	}
	defer gz.Close()
	reader = tar.NewReader(gz)
	fileCount := 0
	var copied int64
	for index := 0; index < len(entries); {
		header, err := reader.Next()
		if err != nil {
			return 0, errors.New("repository archive changed while extracting")
		}
		name, safe := safeArchiveName(header.Name)
		if !safe || (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir) {
			continue
		}
		want := entries[index]
		index++
		if name != want.name || header.Typeflag != want.header.Typeflag || header.Size != want.header.Size {
			return 0, errors.New("repository archive changed while extracting")
		}
		if stripRoot {
			if name == root {
				continue
			}
			name = strings.TrimPrefix(name, root+"/")
		}
		if name == "" {
			continue
		}
		destination := filepath.Join(workDir, filepath.FromSlash(name))
		rel, err := filepath.Rel(workDir, destination)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return 0, errors.New("repository archive path escapes extraction directory")
		}
		if header.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(destination, 0700); err != nil {
				return 0, fmt.Errorf("create archive directory: %w", err)
			}
			if err := os.Chmod(destination, 0700); err != nil {
				return 0, err
			}
			continue
		}
		if header.Size > maxArchiveExpanded-copied {
			return 0, errors.New("repository archive exceeds uncompressed size limit")
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			return 0, fmt.Errorf("create archive parent directory: %w", err)
		}
		for parent := filepath.Dir(destination); parent != workDir; parent = filepath.Dir(parent) {
			if err := os.Chmod(parent, 0700); err != nil {
				return 0, fmt.Errorf("set archive directory permissions: %w", err)
			}
		}
		mode := os.FileMode(0600)
		if header.Mode&0111 != 0 {
			mode = 0700
		}
		output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return 0, fmt.Errorf("create archive file: %w", err)
		}
		written, copyErr := io.CopyN(output, reader, header.Size)
		closeErr := output.Close()
		if copyErr != nil || closeErr != nil || written != header.Size {
			return 0, errors.Join(errors.New("extract archive file failed"), copyErr, closeErr)
		}
		if err := os.Chmod(destination, mode); err != nil {
			return 0, fmt.Errorf("set archive file permissions: %w", err)
		}
		copied += written
		fileCount++
	}
	return fileCount, nil
}

func safeArchiveName(raw string) (string, bool) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") {
		return "", false
	}
	for _, char := range raw {
		if char == 0 || unicode.IsControl(char) {
			return "", false
		}
	}
	trimmed := strings.TrimSuffix(raw, "/")
	segments := strings.Split(trimmed, "/")
	for _, segment := range segments {
		if segment == ".." || strings.EqualFold(segment, ".git") {
			return "", false
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}
