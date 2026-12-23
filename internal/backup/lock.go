package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const retryAfterSeconds = 30

type ActiveRun struct {
	ID        string    `json:"run_id"`
	Mode      string    `json:"mode"`
	StartedAt time.Time `json:"started_at"`
}

type ConflictError struct {
	RunID      string `json:"run_id"`
	RetryAfter int    `json:"retry_after"`
}

func (e *ConflictError) Error() string {
	if e.RunID == "" {
		return "another backup process holds the data directory lock"
	}
	return "backup already running: " + e.RunID
}

func acquireLock(dataDir string, active ActiveRun) (*os.File, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, ".octobackup.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
		var running ActiveRun
		// A process may have acquired the lock just before publishing its run ID.
		for attempt := 0; attempt < 5; attempt++ {
			data, readErr := os.ReadFile(path)
			if readErr == nil && json.Unmarshal(data, &running) == nil && running.ID != "" {
				break
			}
			running = ActiveRun{}
			time.Sleep(5 * time.Millisecond)
		}
		return nil, &ConflictError{RunID: running.ID, RetryAfter: retryAfterSeconds}
	}
	data, err := json.Marshal(active)
	if err == nil {
		err = file.Truncate(0)
	}
	if err == nil {
		_, err = file.WriteAt(data, 0)
	}
	if err != nil {
		releaseLock(file)
		return nil, err
	}
	return file, nil
}

func releaseLock(file *os.File) {
	_ = file.Truncate(0)
	_ = file.Close() // Closing releases the flock. Keep the inode in place.
}

func freeDiskMB(dataDir string) (uint64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dataDir, &fs); err != nil {
		return 0, err
	}
	const mib = 1024 * 1024
	return uint64(fs.Bavail) * uint64(fs.Bsize) / mib, nil
}
