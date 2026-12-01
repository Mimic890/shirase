package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Mimic890/shirase/internal/match"
	"github.com/Mimic890/shirase/internal/titlemap"
)

// meta keys for the id map lifecycle.
const (
	metaMapETag       = "map_etag"
	metaMapRefreshed  = "map_refreshed_at"
	mapFetchTimeout   = 2 * time.Minute
	mapRefreshBackoff = 24 * time.Hour
)

// loadIndex returns the id map, downloading it when the stored copy is older
// than the configured refresh interval.
//
// A missing map is not fatal: resolution degrades to AniList search and the
// caller still gets a usable service. That is deliberate - an outage of a GitHub
// raw file should not stop the notifier.
func (a *app) loadIndex(ctx context.Context) match.Index {
	path := a.cfg.Mapping.Path
	etag, _ := a.store.Meta(ctx, metaMapETag)
	refreshedAt, _ := a.store.Meta(ctx, metaMapRefreshed)

	stored, statErr := os.Stat(path)
	needsRefresh := statErr != nil

	if !needsRefresh {
		if when, err := time.Parse(time.RFC3339, refreshedAt); err == nil {
			needsRefresh = time.Since(when) >= a.cfg.Mapping.Refresh.Std()
		} else if statErr == nil {
			// No record of a refresh but a file exists: trust its age.
			needsRefresh = time.Since(stored.ModTime()) >= a.cfg.Mapping.Refresh.Std()
		}
	}

	if needsRefresh {
		if err := a.refreshIndex(ctx, path, etag); err != nil {
			a.log.Warn("could not refresh the id map, using the stored copy", "error", err)
		}
	}

	index, err := titlemap.ParseFile(path)
	if err != nil {
		a.log.Warn("id map unavailable, falling back to title search", "error", err)
		return nil
	}

	a.log.Info("id map loaded", "entries", index.Len(), "path", path)
	return index
}

// refreshIndex downloads the map and records its ETag.
func (a *app) refreshIndex(ctx context.Context, path, etag string) error {
	fetchCtx, cancel := context.WithTimeout(ctx, mapFetchTimeout)
	defer cancel()

	result, err := titlemap.Fetch(fetchCtx, &http.Client{Timeout: mapFetchTimeout}, a.cfg.Mapping.URL, etag)
	if err != nil {
		return err
	}

	if result.NotModified {
		a.log.Debug("id map unchanged upstream")
		return a.store.SetMeta(ctx, metaMapRefreshed, time.Now().UTC().Format(time.RFC3339))
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(path, result.Body, 0o640); err != nil {
		return err
	}

	if err := a.store.SetMeta(ctx, metaMapETag, result.ETag); err != nil {
		return err
	}
	return a.store.SetMeta(ctx, metaMapRefreshed, time.Now().UTC().Format(time.RFC3339))
}
