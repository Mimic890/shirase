package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Mimic890/shirase/internal/anilist"
	"github.com/Mimic890/shirase/internal/digest"
	"github.com/Mimic890/shirase/internal/store"
	"github.com/Mimic890/shirase/internal/tracker"
)

// maxSequelHops bounds how far past the last known season the checker walks
// looking for an announced continuation.
const maxSequelHops = 3

// check compares every resolved title with what AniList says has aired, and
// stores anything new. It never sends: delivery is the digest's job.
func (a *app) check(ctx context.Context) error {
	client, err := anilist.New(a.cfg.AniList.URL, a.cfg.Jellyfin.Timeout.Std(), a.cfg.AniList.MinInterval.Std())
	if err != nil {
		return err
	}

	titles, err := a.store.Titles(ctx)
	if err != nil {
		return err
	}

	var evaluated, created, skipped int

	for _, title := range titles {
		if title.MatchState != store.StateMatched {
			skipped++
			continue
		}

		chain, err := a.store.Chain(ctx, title.ID)
		if err != nil {
			return err
		}
		if len(chain) == 0 {
			skipped++
			continue
		}

		findings, err := a.evaluate(ctx, client, title, chain)
		if err != nil {
			a.log.Warn("title could not be evaluated", "title", title.Name, "error", err)
			skipped++
			continue
		}
		evaluated++

		for _, finding := range findings {
			inserted, err := a.storeEvent(ctx, title, finding)
			if err != nil {
				return err
			}
			if inserted {
				created++
				a.log.Debug("new event", "title", title.Name, "kind", finding.Kind, "aired", finding.Aired)
			}
		}
	}

	fmt.Printf("check: %d titles evaluated, %d new events, %d skipped\n", evaluated, created, skipped)
	return nil
}

// storeEvent writes one finding, converting it into the payload the digest
// renders later. Storing before sending is what makes a failed delivery safe.
func (a *app) storeEvent(ctx context.Context, title store.Title, finding tracker.Finding) (bool, error) {
	news := digest.News{
		Kind:        finding.Kind,
		LibraryID:   title.ID,
		LibraryName: title.Name,
		TitleName:   finding.Title,
		SeasonIndex: finding.SeasonIndex,
		Owned:       finding.Owned,
		Aired:       finding.Aired,
		Total:       finding.Total,
		AirDate:     finding.AirDate,
		CoverURL:    finding.CoverURL,
		SiteURL:     finding.SiteURL,
	}

	payload, err := json.Marshal(news)
	if err != nil {
		return false, fmt.Errorf("check: encode event for %s: %w", title.Name, err)
	}

	return a.store.AddEvent(ctx, store.Event{
		TitleID:    title.ID,
		TitleName:  title.Name,
		Kind:       finding.Kind,
		MediaID:    finding.MediaID,
		DedupeKey:  finding.DedupeKey(),
		Payload:    payload,
		DetectedAt: time.Now(),
	})
}

// evaluate builds the chain for one title, extends it with announced sequels and
// returns the findings.
func (a *app) evaluate(ctx context.Context, client *anilist.Client, title store.Title, chain []store.ChainEntry) ([]tracker.Finding, error) {
	placement := make(map[int]tracker.Placement, len(chain))
	ids := make([]int, 0, len(chain))

	for _, entry := range chain {
		ids = append(ids, entry.AniListID)
		placement[entry.AniListID] = tracker.Placement{Season: entry.Season, HasSeason: entry.HasSeason}
	}

	media, err := a.fetchMedia(ctx, client, ids)
	if err != nil {
		return nil, err
	}

	// The map usually stops at the last released season; a continuation
	// announced since then only exists as a relation from that season.
	extra, err := a.sequels(ctx, client, media, ids)
	if err != nil {
		return nil, err
	}

	nodes := tracker.FromMedia(append(media, extra...), placement)
	return tracker.Evaluate(nodes, title.Owned), nil
}

// fetchMedia reads entries from the cache and only requests the missing ones.
func (a *app) fetchMedia(ctx context.Context, client *anilist.Client, ids []int) ([]anilist.Media, error) {
	now := time.Now()
	cacheTTL := a.cfg.AniList.CacheTTL.Std()

	out := make([]anilist.Media, 0, len(ids))
	missing := make([]int, 0, len(ids))

	for _, id := range ids {
		payload, ok, err := a.store.FreshMedia(ctx, id, cacheTTL, now)
		if err != nil {
			return nil, err
		}
		if ok {
			var cached anilist.Media
			if err := json.Unmarshal(payload, &cached); err == nil && cached.ID == id {
				out = append(out, cached)
				continue
			}
		}
		missing = append(missing, id)
	}

	if len(missing) == 0 {
		return out, nil
	}

	fetched, err := client.MediaByIDs(ctx, missing)
	if err != nil {
		return nil, err
	}

	for _, media := range fetched {
		payload, err := json.Marshal(media)
		if err != nil {
			continue
		}
		if err := a.store.PutMedia(ctx, media.ID, payload); err != nil {
			return nil, err
		}
		out = append(out, media)
	}
	return out, nil
}

// sequels walks SEQUEL relations forward from the last known season, caching
// what it finds. A failure here is not fatal: the chain simply stays as stored.
func (a *app) sequels(ctx context.Context, client *anilist.Client, media []anilist.Media, known []int) ([]anilist.Media, error) {
	if len(media) == 0 {
		return nil, nil
	}

	seen := make(map[int]bool, len(known)+maxSequelHops)
	for _, id := range known {
		seen[id] = true
	}

	byID := make(map[int]anilist.Media, len(media))
	for _, m := range media {
		byID[m.ID] = m
	}

	// The last node is the latest season the map knows about.
	last := media[len(media)-1]
	for _, m := range media {
		if m.StartDate.Time().After(last.StartDate.Time()) {
			last = m
		}
	}

	var out []anilist.Media
	current := last

	for hop := 0; hop < maxSequelHops; hop++ {
		next := 0
		for _, sequel := range current.Related(anilist.RelationSequel) {
			if sequel != nil && sequel.ID != 0 && !seen[sequel.ID] {
				next = sequel.ID
				break
			}
		}
		if next == 0 {
			break
		}
		seen[next] = true

		fetched, ok := byID[next]
		if !ok {
			var err error
			fetched, err = a.cachedMedia(ctx, client, next)
			if err != nil {
				a.log.Debug("could not read sequel", "media", next, "error", err)
				break
			}
		}

		// A film or OVA attached to the series is not a new season. Keep walking
		// in case a proper season follows it, but do not report it.
		if !tracker.Serialised(fetched.Format) {
			current = fetched
			continue
		}

		out = append(out, fetched)
		current = fetched
	}

	return out, nil
}

// cachedMedia reads one entry through the cache, so a scheduled check does not
// re-request sequels it already knows.
func (a *app) cachedMedia(ctx context.Context, client *anilist.Client, id int) (anilist.Media, error) {
	payload, ok, err := a.store.FreshMedia(ctx, id, a.cfg.AniList.CacheTTL.Std(), time.Now())
	if err != nil {
		return anilist.Media{}, err
	}
	if ok {
		var cached anilist.Media
		if err := json.Unmarshal(payload, &cached); err == nil && cached.ID == id {
			return cached, nil
		}
	}

	fetched, err := client.MediaByID(ctx, id)
	if err != nil {
		return anilist.Media{}, err
	}
	if payload, err := json.Marshal(fetched); err == nil {
		_ = a.store.PutMedia(ctx, fetched.ID, payload)
	}
	return fetched, nil
}
