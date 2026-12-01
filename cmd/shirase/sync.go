package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/Mimic890/shirase/internal/anilist"
	"github.com/Mimic890/shirase/internal/jellyfin"
	"github.com/Mimic890/shirase/internal/match"
	"github.com/Mimic890/shirase/internal/store"
)

// scanWorkers bounds concurrent episode counting. Jellyfin is on the same host,
// so a handful of workers is enough to hide latency without flooding it.
const scanWorkers = 4

// summary is what a sync reports.
type summary struct {
	total     int
	stored    int
	matched   int
	ambiguous int
	empty     int
	failed    int
	bySource  map[match.Source]int
}

// sync reads the library, resolves every series and stores the result.
func (a *app) sync(ctx context.Context) error {
	index := a.loadIndex(ctx)

	client, err := jellyfin.New(a.cfg.Jellyfin.URL, a.cfg.Jellyfin.APIKey, a.cfg.Jellyfin.Timeout.Std())
	if err != nil {
		return err
	}

	info, err := client.Info(ctx)
	if err != nil {
		return fmt.Errorf("read server info: %w", err)
	}
	a.log.Info("connected to jellyfin", "server", info.ServerName, "version", info.Version)

	libraries, err := client.Libraries(ctx)
	if err != nil {
		return fmt.Errorf("list libraries: %w", err)
	}

	selected, err := selectLibraries(libraries, a.cfg.Jellyfin.LibraryIDs)
	if err != nil {
		return err
	}

	var series []jellyfin.Series
	for _, library := range selected {
		items, err := client.Series(ctx, library.ItemID)
		if err != nil {
			return fmt.Errorf("read library %q: %w", library.Name, err)
		}
		a.log.Debug("library read", "name", library.Name, "series", len(items))
		series = append(series, items...)
	}

	series = filterGenre(series, a.cfg.Jellyfin.Genre)
	if len(series) == 0 {
		fmt.Println("sync: no series matched")
		return nil
	}

	anilistClient, err := anilist.New(a.cfg.AniList.URL, a.cfg.Jellyfin.Timeout.Std(), a.cfg.AniList.MinInterval.Std())
	if err != nil {
		return err
	}
	resolver := match.New(index, anilistClient, a.store, a.cfg.Match.MinConfidence)
	resolver.MAL = anilistClient

	result, err := a.scan(ctx, client, resolver, series)
	if err != nil {
		return err
	}

	if err := a.prune(ctx, result, series); err != nil {
		return err
	}

	a.report(result)
	return nil
}

// scan counts episodes and resolves every series, then writes the results. The
// network part runs in parallel; the database part stays sequential because
// SQLite writes are serialised anyway.
func (a *app) scan(ctx context.Context, client *jellyfin.Client, resolver *match.Resolver, series []jellyfin.Series) (summary, error) {
	type job struct {
		series jellyfin.Series
		owned  int
		result match.Result
		err    error
	}

	jobs := make(chan jellyfin.Series)
	results := make(chan job)

	var workers sync.WaitGroup
	for i := 0; i < scanWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for s := range jobs {
				owned, err := client.OwnedEpisodes(ctx, s.ID)
				if err != nil {
					results <- job{series: s, err: err}
					continue
				}
				resolved, err := resolver.Resolve(ctx, toMatchSeries(s, owned))
				results <- job{series: s, owned: owned, result: resolved, err: err}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, s := range series {
			select {
			case <-ctx.Done():
				return
			case jobs <- s:
			}
		}
	}()

	go func() {
		workers.Wait()
		close(results)
	}()

	out := summary{bySource: make(map[match.Source]int)}

	for item := range results {
		out.total++

		if item.err != nil {
			out.failed++
			a.log.Warn("series skipped", "name", item.series.Name, "error", item.err)
			continue
		}
		if item.owned == 0 {
			out.empty++
			a.log.Debug("series has no episodes on disk", "name", item.series.Name)
			continue
		}

		title := store.Title{
			ID:         item.series.ID,
			Name:       item.series.Name,
			Year:       item.series.Year,
			Owned:      item.owned,
			Confidence: item.result.Confidence,
			MatchState: store.StateAmbiguous,
		}

		chain := make([]store.ChainEntry, 0, len(item.result.Chain))
		for _, entry := range item.result.Chain {
			chain = append(chain, store.ChainEntry{
				AniListID: entry.AniListID,
				Season:    entry.Season,
				HasSeason: entry.HasSeason,
			})
		}

		if item.result.Matched && len(chain) > 0 {
			title.MatchState = store.StateMatched
			title.AniListID = chain[0].AniListID
			out.matched++
		} else {
			chain = nil // an unconfirmed guess must not drive alerts
			out.ambiguous++
		}

		out.bySource[item.result.Source]++
		out.stored++

		if err := a.store.PutTitle(ctx, title); err != nil {
			return out, err
		}
		if err := a.store.PutChain(ctx, title.ID, chain); err != nil {
			return out, err
		}
	}

	return out, ctx.Err()
}

// prune removes titles that are no longer in the library. It is skipped when any
// series failed to read, so a temporary error cannot empty the database.
func (a *app) prune(ctx context.Context, result summary, series []jellyfin.Series) error {
	if result.failed > 0 {
		a.log.Warn("skipping removal of missing titles because some series failed to read")
		return nil
	}

	present := make(map[string]bool, len(series))
	for _, s := range series {
		present[s.ID] = true
	}

	stored, err := a.store.Titles(ctx)
	if err != nil {
		return err
	}

	for _, title := range stored {
		if present[title.ID] {
			continue
		}
		a.log.Info("title left the library", "name", title.Name)
		if err := a.store.DeleteTitle(ctx, title.ID); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) report(s summary) {
	fmt.Printf("sync: %d series, %d stored, %d matched, %d ambiguous, %d empty, %d failed\n",
		s.total, s.stored, s.matched, s.ambiguous, s.empty, s.failed)

	for _, source := range []match.Source{match.SourcePinned, match.SourceTMDB, match.SourceTVDB, match.SourceAniList, match.SourceSearch, match.SourceNone} {
		if count := s.bySource[source]; count > 0 {
			fmt.Printf("  %-8s %d\n", source, count)
		}
	}
	if s.ambiguous > 0 {
		fmt.Println("  ambiguous titles: shirase match list")
	}
}

// selectLibraries applies the configured ids, or falls back to custom libraries
// (no collection type), which is where a curated anime library usually lives.
func selectLibraries(all []jellyfin.Library, ids []string) ([]jellyfin.Library, error) {
	if len(ids) > 0 {
		want := make(map[string]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}

		var out []jellyfin.Library
		for _, library := range all {
			if want[library.ItemID] {
				out = append(out, library)
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("none of the configured library ids exist on the server: %v", ids)
		}
		return out, nil
	}

	var custom []jellyfin.Library
	for _, library := range all {
		if library.CollectionType == "" {
			custom = append(custom, library)
		}
	}
	if len(custom) == 0 {
		return nil, errors.New("no custom libraries found, set jellyfin.library_ids")
	}
	return custom, nil
}

// filterGenre keeps series carrying one genre. An empty genre keeps everything:
// Jellyfin returns genres in the server's language, so a hardcoded "Anime" would
// silently match nothing on a localised server.
func filterGenre(series []jellyfin.Series, genre string) []jellyfin.Series {
	genre = strings.TrimSpace(genre)
	if genre == "" {
		return series
	}

	out := make([]jellyfin.Series, 0, len(series))
	for _, s := range series {
		for _, g := range s.Genres {
			if strings.EqualFold(g, genre) {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

// toMatchSeries converts a library series into the resolver's input.
func toMatchSeries(s jellyfin.Series, owned int) match.Series {
	return match.Series{
		ID:       s.ID,
		Name:     s.Name,
		Year:     s.Year,
		Episodes: owned,
		TMDB:     providerInt(s, "Tmdb"),
		TVDB:     providerInt(s, "Tvdb"),
		AniList:  providerInt(s, "AniList"),
	}
}

func providerInt(s jellyfin.Series, name string) int {
	raw := s.ProviderID(name)
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}
