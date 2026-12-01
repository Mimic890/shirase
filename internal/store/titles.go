package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Match states for a title.
const (
	// StateMatched means the title is resolved to one AniList entry or a chain.
	StateMatched = "matched"
	// StateAmbiguous means resolution was not confident enough to trust.
	StateAmbiguous = "ambiguous"
	// StateGone means the upstream entry disappeared.
	StateGone = "gone"
)

// Title is one series as it exists in the library, plus what it resolves to.
type Title struct {
	ID         string // Jellyfin item id
	Name       string // library name, in the owner's language
	Year       int
	AniListID  int
	Confidence float64
	MatchState string
	Owned      int // real episodes on disk
	UpdatedAt  time.Time
}

// PutTitle inserts or replaces a title.
func (s *Store) PutTitle(ctx context.Context, t Title) error {
	if t.ID == "" {
		return errors.New("store: title id is required")
	}
	if t.MatchState == "" {
		t.MatchState = StateMatched
	}
	updated := t.UpdatedAt
	if updated.IsZero() {
		updated = time.Now()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO titles (id, name, year, anilist_id, confidence, match_state, owned, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name        = excluded.name,
			year        = excluded.year,
			anilist_id  = excluded.anilist_id,
			confidence  = excluded.confidence,
			match_state = excluded.match_state,
			owned       = excluded.owned,
			updated_at  = excluded.updated_at`,
		t.ID, t.Name, t.Year, t.AniListID, t.Confidence, t.MatchState, t.Owned, formatTime(updated))
	if err != nil {
		return fmt.Errorf("store: put title %s: %w", t.ID, err)
	}
	return nil
}

// Title reads one title. A missing row returns ErrNotFound.
func (s *Store) Title(ctx context.Context, id string) (Title, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, year, anilist_id, confidence, match_state, owned, updated_at
		FROM titles WHERE id = ?`, id)

	t, err := scanTitle(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Title{}, fmt.Errorf("store: title %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Title{}, fmt.Errorf("store: read title %s: %w", id, err)
	}
	return t, nil
}

// Titles reads every title ordered by name.
func (s *Store) Titles(ctx context.Context) ([]Title, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, year, anilist_id, confidence, match_state, owned, updated_at
		FROM titles ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("store: list titles: %w", err)
	}
	defer rows.Close()

	var out []Title
	for rows.Next() {
		t, err := scanTitle(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan title: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TitlesByState lists titles in one match state.
func (s *Store) TitlesByState(ctx context.Context, state string) ([]Title, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, year, anilist_id, confidence, match_state, owned, updated_at
		FROM titles WHERE match_state = ? ORDER BY name`, state)
	if err != nil {
		return nil, fmt.Errorf("store: list titles by state: %w", err)
	}
	defer rows.Close()

	var out []Title
	for rows.Next() {
		t, err := scanTitle(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan title: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTitle removes a title and its events, for titles that left the library.
func (s *Store) DeleteTitle(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: delete title %s: %w", id, err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE title_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete title events %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM title_chain WHERE title_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete title chain %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM titles WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete title %s: %w", id, err)
	}
	return tx.Commit()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanTitle(sc scanner) (Title, error) {
	var (
		t       Title
		updated string
	)
	if err := sc.Scan(&t.ID, &t.Name, &t.Year, &t.AniListID, &t.Confidence,
		&t.MatchState, &t.Owned, &updated); err != nil {
		return Title{}, err
	}
	parsed, err := parseTime(updated)
	if err != nil {
		return Title{}, err
	}
	t.UpdatedAt = parsed
	return t, nil
}

// SetPin stores a manual decision. It outlives resyncs and is never
// re-evaluated.
func (s *Store) SetPin(ctx context.Context, jellyfinID string, anilistID int) error {
	if jellyfinID == "" {
		return errors.New("store: pin needs a jellyfin id")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pins (jellyfin_id, anilist_id, created_at) VALUES (?, ?, ?)
		ON CONFLICT (jellyfin_id) DO UPDATE SET anilist_id = excluded.anilist_id`,
		jellyfinID, anilistID, now())
	if err != nil {
		return fmt.Errorf("store: pin %s: %w", jellyfinID, err)
	}
	return nil
}

// Pin reads a manual decision. The boolean reports whether one exists.
func (s *Store) Pin(ctx context.Context, jellyfinID string) (int, bool, error) {
	var anilistID int
	err := s.db.QueryRowContext(ctx,
		`SELECT anilist_id FROM pins WHERE jellyfin_id = ?`, jellyfinID).Scan(&anilistID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("store: read pin %s: %w", jellyfinID, err)
	}
	return anilistID, true, nil
}

// DeletePin forgets a manual decision.
func (s *Store) DeletePin(ctx context.Context, jellyfinID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM pins WHERE jellyfin_id = ?`, jellyfinID); err != nil {
		return fmt.Errorf("store: delete pin %s: %w", jellyfinID, err)
	}
	return nil
}
