// Package store keeps the SQLite database: a cache of upstream responses, the
// resolved titles, and the event log with delivery state.
//
// Nothing here is authoritative. Jellyfin and AniList are; a deleted database is
// rebuilt by the next sync, and a disagreement is resolved in their favour.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// schemaVersion is the version this binary expects. Bump it when the schema
// changes and add the matching migration.
const schemaVersion = 2

// Store is a handle on the database.
type Store struct {
	db *sql.DB
}

// Open opens the database, creating the file and its directory if needed, and
// applies pending migrations.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("store: empty database path")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("store: create directory %s: %w", dir, err)
		}
	}

	dsn := "file:" + url.PathEscape(path) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	// SQLite writes are serialised anyway; one connection avoids lock churn.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// migrate brings the schema up to date.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS meta (
			key   TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`); err != nil {
		return fmt.Errorf("store: create meta: %w", err)
	}

	version, err := s.MetaInt(ctx, "schema_version")
	if err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("store: database schema %d is newer than this binary (%d)", version, schemaVersion)
	}
	if version > len(migrations) {
		return fmt.Errorf("store: no migration path from schema %d", version)
	}

	for _, batch := range migrations[version:] {
		for _, stmt := range batch {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("store: migrate from %d: %w", version, err)
			}
		}
	}
	return s.SetMeta(ctx, "schema_version", fmt.Sprint(schemaVersion))
}

// migrations holds one entry per version step, applied in order.
var migrations = [][]string{
	// 0 -> 1
	{
		`CREATE TABLE IF NOT EXISTS titles (
			id          TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			year        INTEGER NOT NULL DEFAULT 0,
			anilist_id  INTEGER NOT NULL DEFAULT 0,
			confidence  REAL NOT NULL DEFAULT 0,
			match_state TEXT NOT NULL DEFAULT 'matched',
			owned       INTEGER NOT NULL DEFAULT 0,
			updated_at  TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS pins (
			jellyfin_id TEXT PRIMARY KEY,
			anilist_id  INTEGER NOT NULL,
			created_at  TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS media (
			anilist_id INTEGER PRIMARY KEY,
			payload    BLOB NOT NULL,
			fetched_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS events (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			title_id    TEXT NOT NULL,
			title_name  TEXT NOT NULL DEFAULT '',
			kind        TEXT NOT NULL,
			media_id    INTEGER NOT NULL,
			dedupe_key  TEXT NOT NULL,
			payload     BLOB NOT NULL,
			detected_at TEXT NOT NULL,
			notified_at TEXT,
			UNIQUE (title_id, kind, dedupe_key)
		)`,
		`CREATE INDEX IF NOT EXISTS events_pending_idx ON events (detected_at) WHERE notified_at IS NULL`,
	},
	// 1 -> 2: the ordered AniList chain behind one library series
	{
		`CREATE TABLE IF NOT EXISTS title_chain (
			title_id   TEXT NOT NULL,
			position   INTEGER NOT NULL,
			anilist_id INTEGER NOT NULL,
			season     INTEGER NOT NULL DEFAULT 0,
			has_season INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (title_id, position)
		)`,
		`CREATE INDEX IF NOT EXISTS title_chain_media_idx ON title_chain (anilist_id)`,
	},
}

// now stamps every row consistently, in UTC and sortable as text.
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("store: parse time %q: %w", s, err)
	}
	return t, nil
}

// Meta reads a value from the key-value table. A missing key returns "".
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("store: read meta %s: %w", key, err)
	}
	return value, nil
}

// MetaInt reads an integer value from the key-value table.
func (s *Store) MetaInt(ctx context.Context, key string) (int, error) {
	raw, err := s.Meta(ctx, key)
	if err != nil || raw == "" {
		return 0, err
	}
	var value int
	if _, err := fmt.Sscan(raw, &value); err != nil {
		return 0, fmt.Errorf("store: meta %s is not a number: %q", key, raw)
	}
	return value, nil
}

// SetMeta writes a value to the key-value table.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("store: write meta %s: %w", key, err)
	}
	return nil
}
