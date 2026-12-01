package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PutMedia caches an upstream response keyed by AniList media id.
func (s *Store) PutMedia(ctx context.Context, anilistID int, payload []byte) error {
	if anilistID <= 0 {
		return fmt.Errorf("store: invalid media id %d", anilistID)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media (anilist_id, payload, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT (anilist_id) DO UPDATE SET
			payload    = excluded.payload,
			fetched_at = excluded.fetched_at`,
		anilistID, payload, now())
	if err != nil {
		return fmt.Errorf("store: put media %d: %w", anilistID, err)
	}
	return nil
}

// Media reads a cached response with the time it was stored.
func (s *Store) Media(ctx context.Context, anilistID int) ([]byte, time.Time, error) {
	var (
		payload []byte
		fetched string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT payload, fetched_at FROM media WHERE anilist_id = ?`, anilistID).
		Scan(&payload, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, fmt.Errorf("store: media %d: %w", anilistID, ErrNotFound)
	}
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("store: read media %d: %w", anilistID, err)
	}

	at, err := parseTime(fetched)
	if err != nil {
		return nil, time.Time{}, err
	}
	return payload, at, nil
}

// FreshMedia returns a cached response only if it is younger than maxAge. The
// boolean reports whether it was usable.
func (s *Store) FreshMedia(ctx context.Context, anilistID int, maxAge time.Duration, at time.Time) ([]byte, bool, error) {
	payload, fetched, err := s.Media(ctx, anilistID)
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if at.IsZero() {
		at = time.Now()
	}
	if at.Sub(fetched) > maxAge {
		return nil, false, nil
	}
	return payload, true, nil
}

// PruneMedia drops cache entries older than the given time and reports how many
// were removed.
func (s *Store) PruneMedia(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM media WHERE fetched_at < ?`, formatTime(olderThan))
	if err != nil {
		return 0, fmt.Errorf("store: prune media: %w", err)
	}
	return res.RowsAffected()
}
