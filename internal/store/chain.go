package store

import (
	"context"
	"fmt"
)

// ChainEntry is one AniList entry behind a library series, in viewing order.
type ChainEntry struct {
	AniListID int
	Season    int
	HasSeason bool
}

// PutChain replaces the whole chain of a title in one transaction, so a failed
// resolution never leaves a half-written chain behind.
func (s *Store) PutChain(ctx context.Context, titleID string, chain []ChainEntry) error {
	if titleID == "" {
		return fmt.Errorf("store: chain needs a title")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: chain %s: %w", titleID, err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM title_chain WHERE title_id = ?`, titleID); err != nil {
		return fmt.Errorf("store: clear chain %s: %w", titleID, err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO title_chain (title_id, position, anilist_id, season, has_season)
		VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("store: chain %s: %w", titleID, err)
	}
	defer stmt.Close()

	for position, entry := range chain {
		hasSeason := 0
		if entry.HasSeason {
			hasSeason = 1
		}
		if _, err := stmt.ExecContext(ctx, titleID, position, entry.AniListID, entry.Season, hasSeason); err != nil {
			return fmt.Errorf("store: chain %s position %d: %w", titleID, position, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: chain %s: %w", titleID, err)
	}
	return nil
}

// Chain reads the chain of a title, ordered by position. A title without a
// chain returns an empty slice, not an error.
func (s *Store) Chain(ctx context.Context, titleID string) ([]ChainEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT anilist_id, season, has_season
		FROM title_chain WHERE title_id = ? ORDER BY position`, titleID)
	if err != nil {
		return nil, fmt.Errorf("store: read chain %s: %w", titleID, err)
	}
	defer rows.Close()

	var out []ChainEntry
	for rows.Next() {
		var (
			entry     ChainEntry
			hasSeason int
		)
		if err := rows.Scan(&entry.AniListID, &entry.Season, &hasSeason); err != nil {
			return nil, fmt.Errorf("store: scan chain %s: %w", titleID, err)
		}
		entry.HasSeason = hasSeason == 1
		out = append(out, entry)
	}
	return out, rows.Err()
}

// TitlesWithChain returns the ids of every title that has at least one chain
// entry, which is the set the checker has to evaluate.
func (s *Store) TitlesWithChain(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT title_id FROM title_chain ORDER BY title_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list titles with chain: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: scan title id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
