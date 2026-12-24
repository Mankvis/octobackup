package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Mankvis/octobackup/internal/api"
	"github.com/Mankvis/octobackup/internal/backup"
	"github.com/Mankvis/octobackup/internal/config"
	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/logbuf"
	"github.com/Mankvis/octobackup/internal/state"
	"github.com/Mankvis/octobackup/internal/version"
	"github.com/Mankvis/octobackup/internal/webui"
	"github.com/Mankvis/octobackup/web"
)

const usage = `Usage:
  octobackup serve --config <path>
  octobackup run --once [--full] --config <path>
  octobackup version`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	command := args[0]
	switch command {
	case "version":
		if len(args) != 1 {
			return errors.New(usage)
		}
		fmt.Fprintln(stdout, "octobackup v"+strings.TrimPrefix(version.Number, "v"))
		return nil
	case "help", "--help", "-h":
		fmt.Fprintln(stdout, usage)
		return nil
	case "serve", "run":
	default:
		return errors.New(usage)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, usage) }
	path := flags.String("config", "config.yaml", "configuration file path")
	var once, full bool
	if command == "run" {
		flags.BoolVar(&once, "once", false, "run one backup")
		flags.BoolVar(&full, "full", false, "fetch every repository")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || (command == "run" && !once) {
		return errors.New(usage)
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	baseLogger := cfg.Log.Logger(stderr)
	logBuffer := logbuf.NewBuffer(logbuf.DefaultCapacity, logbuf.NewRedactor(cfg))
	logger := slog.New(logbuf.NewRingHandler(baseLogger.Handler(), logBuffer))
	git := gitcmd.New()
	store := state.NewJSONStore(cfg.Backup.DataDir)
	if command == "run" {
		runner, _, err := buildComponents(cfg, git, store, logger)
		if err != nil {
			return err
		}
		mode := backup.Incremental
		if full {
			mode = backup.Full
		}
		return runner.Run(ctx, mode)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mgr, err := newRuntimeManager(ctx, *path, cfg, git, store, logBuffer, logger)
	if err != nil {
		return err
	}
	var server *http.Server
	var listener net.Listener
	serverExit := make(chan error, 1)
	if cfg.HTTP.Enabled {
		listener, err = net.Listen("tcp", cfg.HTTP.BindAddr)
		if err != nil {
			return err
		}
		defer listener.Close()
		uiFS := web.DistFS()
		if !webui.Available(uiFS) {
			logger.Warn("WebUI assets not embedded; serving HTTP API only")
		}
		sourceInfos := make([]api.SourceInfo, 0, len(cfg.Sources))
		for _, entry := range cfg.Sources {
			sourceInfos = append(sourceInfos, api.SourceInfo{ID: entry.ID, Type: entry.Type})
		}
		targetInfos := make([]api.TargetInfo, 0, len(cfg.Targets))
		for _, entry := range cfg.Targets {
			targetInfos = append(targetInfos, api.TargetInfo{ID: entry.ID, Type: entry.Type, Name: entry.Name})
		}
		server = api.NewWithOptions(ctx, api.Options{
			HTTP:    cfg.HTTP,
			DataDir: cfg.Backup.DataDir,
			Sources: sourceInfos,
			Targets: targetInfos,
			Schedule: api.ScheduleInfo{
				Enabled: cfg.Schedule.Enabled,
				Cron:    cfg.Schedule.Cron,
				NextRun: mgr.NextRun,
			},
			Runner:           mgr,
			RepoDeleter:      mgr,
			ConfigController: mgr,
			Logs:             logBuffer,
			WebUI:            uiFS,
			Logger:           logger,
		})
	}
	mgr.startSchedule()
	if server != nil {
		go func() { serverExit <- server.Serve(listener) }()
		logger.Info("HTTP listening", "address", listener.Addr().String())
	}
	select {
	case <-ctx.Done():
	case err = <-serverExit:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	cancel()
	mgr.stopSchedule()
	if server != nil {
		shutdownCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		err = errors.Join(err, server.Shutdown(shutdownCtx))
		stop()
	}
	mgr.Wait()
	return err
}
