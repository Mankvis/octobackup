// Package target defines off-site backup destinations and their routed inventory.
package target

import (
	"context"

	"github.com/Mankvis/octobackup/internal/source"
)

type ProbeResult struct {
	OK      bool   `json:"ok"`
	Account string `json:"account,omitempty"`
	Message string `json:"message"`
}
type Prober interface {
	Probe(context.Context) (ProbeResult, error)
}

// SyncTarget consumes successful local backups explicitly routed to this destination.
type SyncTarget interface {
	ID() string
	Sync(context.Context, Batch) (int, error)
}

type Batch struct {
	DataDir          string
	RunID            string
	Repositories     []Repository
	Archived         []string
	LastSuccessCount int
}

type Repository struct {
	source.Repository
	LocalPath string
	WikiPath  string
}
