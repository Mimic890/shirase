package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Event is one discovered change, stored before it is ever sent.
//
// DedupeKey distinguishes repeated events of the same kind for the same title:
// "12-16" for an aired-episode range, "" for a one-off such as an announcement,
// so a later range is a new event rather than a duplicate.
type Event struct {
	ID         int64
	TitleID    string
	TitleName  string
	Kind       string
	MediaID    int
	DedupeKey  string
	Payload    []byte
	DetectedAt time.Time
	NotifiedAt *time.Time
}

// AddEvent stores an event. The boolean is false when an identical event already
// exists, which is how the same news is never reported twice.
func (s *Store) AddEvent(ctx context.Context, e Event) (bool, error) {
	if e.TitleID == "" {
		return false, errors.New("store: event needs a title")
	}
	if e.Kind == "" {
		return false, errors.New("store: event needs a kind")
	}
	detected := e.DetectedAt
	if detected.IsZero() {
		detected = time.Now()
	}
	payload := e.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO events (title_id, title_name, kind, media_id, dedupe_key, payload, detected_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (title_id, kind, dedupe_key) DO NOTHING`,
		e.TitleID, e.TitleName, e.Kind, e.MediaID, e.DedupeKey, payload, formatTime(detected))
	if err != nil {
		return false, fmt.Errorf("store: add event %s/%s: %w", e.TitleID, e.Kind, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: add event %s/%s: %w", e.TitleID, e.Kind, err)
	}
	return affected > 0, nil
}

// PendingEvents returns undelivered events, oldest first.
func (s *Store) PendingEvents(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title_id, title_name, kind, media_id, dedupe_key, payload, detected_at
		FROM events
		WHERE notified_at IS NULL
		ORDER BY detected_at, id
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list pending events: %w", err)
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		var (
			e        Event
			detected string
		)
		if err := rows.Scan(&e.ID, &e.TitleID, &e.TitleName, &e.Kind, &e.MediaID,
			&e.DedupeKey, &e.Payload, &detected); err != nil {
			return nil, fmt.Errorf("store: scan event: %w", err)
		}
		parsed, err := parseTime(detected)
		if err != nil {
			return nil, err
		}
		e.DetectedAt = parsed
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountPending reports how many events are waiting to be delivered.
func (s *Store) CountPending(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events WHERE notified_at IS NULL`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count pending: %w", err)
	}
	return n, nil
}

// MarkNotified records delivery. It is called only after a successful SMTP
// transaction, and only touches rows that are still pending.
func (s *Store) MarkNotified(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}

	args := make([]any, 0, len(ids)+1)
	args = append(args, now())
	placeholders := make([]string, 0, len(ids))
	for _, id := range ids {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}

	query := `UPDATE events SET notified_at = ?
		WHERE notified_at IS NULL AND id IN (` + strings.Join(placeholders, ", ") + `)`

	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("store: mark notified: %w", err)
	}
	return nil
}

// ResetNotified clears delivery state, so pending events ship again. Used when
// a digest was built but never accepted by the server.
func (s *Store) ResetNotified(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, len(ids))
	placeholders := make([]string, 0, len(ids))
	for _, id := range ids {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	query := `UPDATE events SET notified_at = NULL WHERE id IN (` + strings.Join(placeholders, ", ") + `)`
	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("store: reset notified: %w", err)
	}
	return nil
}

// EventByID reads a single event, mostly for tests and diagnostics.
func (s *Store) EventByID(ctx context.Context, id int64) (Event, error) {
	var (
		e        Event
		detected string
		notified sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, title_id, title_name, kind, media_id, dedupe_key, payload, detected_at, notified_at
		FROM events WHERE id = ?`, id).
		Scan(&e.ID, &e.TitleID, &e.TitleName, &e.Kind, &e.MediaID, &e.DedupeKey,
			&e.Payload, &detected, &notified)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, fmt.Errorf("store: event %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return Event{}, fmt.Errorf("store: read event %d: %w", id, err)
	}

	if e.DetectedAt, err = parseTime(detected); err != nil {
		return Event{}, err
	}
	if notified.Valid {
		t, err := parseTime(notified.String)
		if err != nil {
			return Event{}, err
		}
		e.NotifiedAt = &t
	}
	return e, nil
}
