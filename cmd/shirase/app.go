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

// run is the scheduler. Until the schedule loop lands, it runs one cycle.
func (a *app) run(ctx context.Context, once bool) error {
	if !once {
		return errors.New("the schedule loop is not implemented yet, use --once")
	}
	if err := a.check(ctx); err != nil {
		return err
	}
	return a.digest(ctx, true)
}

// sync re-reads the library. Reading Jellyfin lands with the client; for now it
// reports what the store already holds.
func (a *app) sync(ctx context.Context) error {
	titles, err := a.store.Titles(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("library: %d titles in the store\n", len(titles))
	if len(titles) == 0 {
		fmt.Println("nothing stored yet: the Jellyfin client is not wired up")
	}
	return nil
}

// check re-reads the metadata sources and records events.
func (a *app) check(ctx context.Context) error {
	titles, err := a.store.Titles(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("check: %d titles to evaluate, metadata clients not wired up yet\n", len(titles))

	pending, err := a.store.CountPending(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("check: %d events pending delivery\n", pending)
	return nil
}

// digest sends pending events; with dryRun it only reports them.
func (a *app) digest(ctx context.Context, dryRun bool) error {
	if !dryRun {
		return errors.New("sending is not wired up yet, use pending to inspect events")
	}

	events, err := a.store.PendingEvents(ctx, a.cfg.Digest.MaxTitles)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		fmt.Println("digest: nothing to send")
		return nil
	}

	fmt.Printf("digest: %d events would be sent to %v\n", len(events), a.cfg.Mail.To)
	for _, e := range events {
		fmt.Printf("  %s %s media=%d key=%q detected=%s\n",
			e.TitleName, e.Kind, e.MediaID, e.DedupeKey, e.DetectedAt.Format("2006-01-02 15:04"))
	}
	return nil
}

func (a *app) pending(ctx context.Context) error {
	events, err := a.store.PendingEvents(ctx, a.cfg.Digest.MaxTitles)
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
