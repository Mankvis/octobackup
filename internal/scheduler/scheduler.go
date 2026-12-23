// Package scheduler submits cron and startup runs to the shared backup runner.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/robfig/cron/v3"
)

type Starter interface {
	Start(context.Context, string) (string, error)
}

// Scheduler wraps a validated cron schedule so callers can inspect NextRun independently of Start.
type Scheduler struct {
	cfg      config.Schedule
	schedule cron.Schedule
	now      func() time.Time
}

func New(cfg config.Schedule) (*Scheduler, error) {
	if !cfg.Enabled {
		return &Scheduler{cfg: cfg, now: time.Now}, nil
	}
	parsed, err := cfg.Parse()
	if err != nil {
		return nil, err
	}
	return &Scheduler{cfg: cfg, schedule: parsed, now: time.Now}, nil
}

// NextRun computes the next scheduled run time, or nil when scheduling is disabled.
func (s *Scheduler) NextRun() *time.Time {
	if s == nil || !s.cfg.Enabled || s.schedule == nil {
		return nil
	}
	t := s.schedule.Next(s.now())
	return &t
}

func (s *Scheduler) Start(ctx context.Context, runner Starter, logger *slog.Logger) func() {
	if s == nil || !s.cfg.Enabled || s.schedule == nil {
		return func() {}
	}
	clock := cron.New()
	trigger := func() {
		_, err := runner.Start(ctx, backup.Incremental)
		var busy *backup.ConflictError
		switch {
		case errors.As(err, &busy):
			logger.Info("scheduled backup skipped because another run is active", "run_id", busy.RunID)
		case err != nil && ctx.Err() == nil:
			logger.Error("could not start scheduled backup", "error", err)
		}
	}
	clock.Schedule(s.schedule, cron.FuncJob(trigger))
	if s.cfg.RunOnStartup {
		trigger()
	}
	clock.Start()
	return func() { <-clock.Stop().Done() }
}

func Start(ctx context.Context, cfg config.Schedule, runner Starter, logger *slog.Logger) (func(), error) {
	s, err := New(cfg)
	if err != nil {
		return nil, err
	}
	return s.Start(ctx, runner, logger), nil
}
