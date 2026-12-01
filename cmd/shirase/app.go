package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/Mimic890/shirase/internal/config"
	"github.com/Mimic890/shirase/internal/store"
	"github.com/robfig/cron/v3"
)

// app holds what every command needs.
type app struct {
	cfg   *config.Config
	store *store.Store
	log   *slog.Logger
}

func newApp(ctx context.Context, configPath string) (*app, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}

	logger := newLogger(cfg.Log)

	st, err := store.Open(cfg.Database.Path)
	if err != nil {
		return nil, err
	}

	logger.Debug("configuration loaded",
		"jellyfin", cfg.Jellyfin.URL,
		"database", cfg.Database.Path,
		"locale", cfg.Digest.Locale,
	)

	return &app{cfg: cfg, store: st, log: logger}, nil
}

func newLogger(cfg config.Log) *slog.Logger {
	var level slog.Level
	switch cfg.Level {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}
	if cfg.Format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

func (a *app) close() {
	if a.store != nil {
		_ = a.store.Close()
	}
}

// run is the scheduler: rescan the library, check what aired, send the digest.
//
// The steps are independent on purpose. If Jellyfin is down at sync time the
// rescan fails and is logged; the check still runs from what the database
// already knows, so a powered-off media server costs freshness, not alerts.
func (a *app) run(ctx context.Context, once bool) error {
	if once {
		if err := a.sync(ctx); err != nil {
			a.log.Warn("library rescan failed, continuing with stored data", "error", err)
		}
		if err := a.check(ctx); err != nil {
			return err
		}
		return a.digest(ctx, digestOptions{send: true})
	}

	scheduler := cron.New()

	if _, err := scheduler.AddFunc(a.cfg.Schedule.Sync, func() {
		a.job(ctx, "sync", a.sync)
	}); err != nil {
		return fmt.Errorf("schedule.sync: %w", err)
	}

	if _, err := scheduler.AddFunc(a.cfg.Schedule.Check, func() {
		a.job(ctx, "check", a.check)
	}); err != nil {
		return fmt.Errorf("schedule.check: %w", err)
	}

	if _, err := scheduler.AddFunc(a.cfg.Schedule.Digest, func() {
		a.job(ctx, "digest", func(ctx context.Context) error { return a.digest(ctx, digestOptions{send: true}) })
	}); err != nil {
		return fmt.Errorf("schedule.digest: %w", err)
	}

	scheduler.Start()
	a.log.Info("scheduler started",
		"sync", a.cfg.Schedule.Sync,
		"check", a.cfg.Schedule.Check,
		"digest", a.cfg.Schedule.Digest,
	)

	<-ctx.Done()
	scheduler.Stop()
	a.log.Info("scheduler stopped")
	return nil
}

// job runs one scheduled step and logs its outcome instead of dying.
func (a *app) job(ctx context.Context, name string, fn func(context.Context) error) {
	started := a.log.With("job", name)
	started.Info("job started")

	if err := fn(ctx); err != nil {
		started.Error("job failed", "error", err)
		return
	}
	started.Info("job finished")
}

func (a *app) pending(ctx context.Context) error {
	events, err := a.store.PendingEvents(ctx, 200)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		fmt.Println("no pending events")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTITLE\tKIND\tMEDIA\tDEDUPE\tDETECTED")
	for _, e := range events {
		fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%s\t%s\n",
			e.ID, e.TitleName, e.Kind, e.MediaID, e.DedupeKey, e.DetectedAt.Format("2006-01-02 15:04"))
	}
	return w.Flush()
}

// match handles `match list` and `match set`.
func (a *app) match(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: shirase match list | match set <jellyfin-id> <anilist-id>")
	}

	switch args[0] {
	case "list":
		titles, err := a.store.TitlesByState(ctx, store.StateAmbiguous)
		if err != nil {
			return err
		}
		if len(titles) == 0 {
			fmt.Println("no ambiguous titles")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "JELLYFIN ID\tNAME\tYEAR\tCONFIDENCE")
		for _, t := range titles {
			fmt.Fprintf(w, "%s\t%s\t%d\t%.2f\n", t.ID, t.Name, t.Year, t.Confidence)
		}
		return w.Flush()

	case "set":
		if len(args) != 3 {
			return errors.New("usage: shirase match set <jellyfin-id> <anilist-id>")
		}
		anilistID, err := strconv.Atoi(args[2])
		if err != nil || anilistID <= 0 {
			return fmt.Errorf("invalid AniList id %q", args[2])
		}
		if err := a.store.SetPin(ctx, args[1], anilistID); err != nil {
			return err
		}
		fmt.Printf("pinned %s to AniList %d\n", args[1], anilistID)
		return nil

	default:
		return fmt.Errorf("unknown match command %q", args[0])
	}
}
