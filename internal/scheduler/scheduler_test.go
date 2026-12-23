package scheduler

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
)

type starterFunc func(context.Context, string) (string, error)

func (f starterFunc) Start(ctx context.Context, mode string) (string, error) { return f(ctx, mode) }

func TestStartupScheduling(t *testing.T) {
	for _, test := range []struct {
		name             string
		enabled, startup bool
		want             int
	}{
		{"startup", true, true, 1}, {"scheduled only", true, false, 0}, {"disabled", false, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			called := 0
			stop, err := Start(ctx, config.Schedule{Enabled: test.enabled, RunOnStartup: test.startup, Cron: "0 3 1 1 *"}, starterFunc(func(got context.Context, mode string) (string, error) {
				if got != ctx || mode != backup.Incremental {
					t.Error("unexpected scheduled request")
				}
				called++
				return "", &backup.ConflictError{RunID: "already-running"}
			}), logger)
			if err != nil {
				t.Fatal(err)
			}
			stop()
			if called != test.want {
				t.Fatalf("starts: got %d, want %d", called, test.want)
			}
		})
	}
}

func TestSchedulerNextRun(t *testing.T) {
	disabled, err := New(config.Schedule{Enabled: false, Cron: "0 3 * * *"})
	if err != nil || disabled.NextRun() != nil {
		t.Fatalf("disabled next run: %v %v", disabled.NextRun(), err)
	}
	enabled, err := New(config.Schedule{Enabled: true, Cron: "0 3 * * *"})
	if err != nil {
		t.Fatal(err)
	}
	next := enabled.NextRun()
	if next == nil || !next.After(enabled.now()) {
		t.Fatalf("expected future next run, got %v", next)
	}
}
