package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state", "shirase.db")
	s, err := Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s, path
}

func TestOpenCreatesSchema(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	version, err := s.MetaInt(ctx, "schema_version")
	require.NoError(t, err)
	assert.Equal(t, schemaVersion, version)
}

func TestReopenKeepsData(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	require.NoError(t, s.PutTitle(ctx, Title{ID: "a", Name: "Frieren", Owned: 28}))
	require.NoError(t, s.Close())

	again, err := Open(path)
	require.NoError(t, err)
	defer again.Close()

	title, err := again.Title(ctx, "a")
	require.NoError(t, err)
	assert.Equal(t, "Frieren", title.Name)
	assert.Equal(t, 28, title.Owned)
}

func TestTitleRoundTripAndUpsert(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutTitle(ctx, Title{ID: "abc", Name: "Frieren", Year: 2023, AniListID: 154587, Confidence: 0.99, Owned: 12}))

	got, err := s.Title(ctx, "abc")
	require.NoError(t, err)
	assert.Equal(t, "Frieren", got.Name)
	assert.Equal(t, 2023, got.Year)
	assert.Equal(t, 154587, got.AniListID)
	assert.Equal(t, StateMatched, got.MatchState)
	assert.False(t, got.UpdatedAt.IsZero())

	require.NoError(t, s.PutTitle(ctx, Title{ID: "abc", Name: "Frieren", Owned: 28}))
	got, err = s.Title(ctx, "abc")
	require.NoError(t, err)
	assert.Equal(t, 28, got.Owned, "second write must replace the first")
}

func TestTitleNotFound(t *testing.T) {
	s, _ := openTemp(t)
	_, err := s.Title(context.Background(), "missing")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestTitlesSortedByName(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	for _, id := range []string{"1", "2", "3"} {
		require.NoError(t, s.PutTitle(ctx, Title{ID: id, Name: map[string]string{"1": "Violet", "2": "Akira", "3": "Monster"}[id]}))
	}

	titles, err := s.Titles(ctx)
	require.NoError(t, err)
	require.Len(t, titles, 3)
	assert.Equal(t, "Akira", titles[0].Name)
	assert.Equal(t, "Monster", titles[1].Name)
	assert.Equal(t, "Violet", titles[2].Name)
}

func TestTitlesByState(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutTitle(ctx, Title{ID: "1", Name: "A", MatchState: StateAmbiguous}))
	require.NoError(t, s.PutTitle(ctx, Title{ID: "2", Name: "B", MatchState: StateMatched}))

	ambiguous, err := s.TitlesByState(ctx, StateAmbiguous)
	require.NoError(t, err)
	require.Len(t, ambiguous, 1)
	assert.Equal(t, "1", ambiguous[0].ID)
}

func TestDeleteTitleRemovesEvents(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutTitle(ctx, Title{ID: "1", Name: "A"}))
	_, err := s.AddEvent(ctx, Event{TitleID: "1", Kind: "sequel_announced", MediaID: 5})
	require.NoError(t, err)

	require.NoError(t, s.DeleteTitle(ctx, "1"))

	_, err = s.Title(ctx, "1")
	require.ErrorIs(t, err, ErrNotFound)

	n, err := s.CountPending(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
}

func TestAddEventDeduplicates(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	inserted, err := s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 100, DedupeKey: "13-16"})
	require.NoError(t, err)
	assert.True(t, inserted)

	inserted, err = s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 100, DedupeKey: "13-16"})
	require.NoError(t, err)
	assert.False(t, inserted, "identical news must not be stored twice")

	inserted, err = s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 100, DedupeKey: "17-18"})
	require.NoError(t, err)
	assert.True(t, inserted, "a later range is new news")

	inserted, err = s.AddEvent(ctx, Event{TitleID: "1", Kind: "sequel_announced", MediaID: 200})
	require.NoError(t, err)
	assert.True(t, inserted, "another kind is a separate event")
}

func TestAddEventRequiresTitleAndKind(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	_, err := s.AddEvent(ctx, Event{Kind: "x"})
	require.Error(t, err)

	_, err = s.AddEvent(ctx, Event{TitleID: "1"})
	require.Error(t, err)
}

func TestPendingAndMarkNotified(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	for _, key := range []string{"a", "b", "c"} {
		_, err := s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 1, DedupeKey: key})
		require.NoError(t, err)
	}

	pending, err := s.PendingEvents(ctx, 10)
	require.NoError(t, err)
	require.Len(t, pending, 3)
	assert.Nil(t, pending[0].NotifiedAt)

	require.NoError(t, s.MarkNotified(ctx, []int64{pending[0].ID, pending[1].ID}))

	pending, err = s.PendingEvents(ctx, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1, "delivered events must stop being pending")

	n, err := s.CountPending(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	stored, err := s.EventByID(ctx, pending[0].ID)
	require.NoError(t, err)
	assert.Nil(t, stored.NotifiedAt)
}

func TestPendingRespectsLimit(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	for _, key := range []string{"a", "b", "c"} {
		_, err := s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 1, DedupeKey: key})
		require.NoError(t, err)
	}

	pending, err := s.PendingEvents(ctx, 2)
	require.NoError(t, err)
	assert.Len(t, pending, 2)
}

func TestResetNotifiedMakesEventsPendingAgain(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	_, err := s.AddEvent(ctx, Event{TitleID: "1", Kind: "episodes_aired", MediaID: 1})
	require.NoError(t, err)

	pending, err := s.PendingEvents(ctx, 1)
	require.NoError(t, err)
	require.Len(t, pending, 1)

	require.NoError(t, s.MarkNotified(ctx, []int64{pending[0].ID}))
	require.NoError(t, s.ResetNotified(ctx, []int64{pending[0].ID}))

	pending, err = s.PendingEvents(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, pending, 1)
}

func TestPins(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	id, ok, err := s.Pin(ctx, "abc")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, id)

	require.NoError(t, s.SetPin(ctx, "abc", 154587))
	id, ok, err = s.Pin(ctx, "abc")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 154587, id)

	require.NoError(t, s.SetPin(ctx, "abc", 166873))
	id, _, err = s.Pin(ctx, "abc")
	require.NoError(t, err)
	assert.Equal(t, 166873, id, "pinning again replaces the decision")

	require.NoError(t, s.DeletePin(ctx, "abc"))
	_, ok, err = s.Pin(ctx, "abc")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestMediaCache(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	_, ok, err := s.FreshMedia(ctx, 42, time.Hour, time.Now())
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, s.PutMedia(ctx, 42, []byte(`{"id":42}`)))

	payload, ok, err := s.FreshMedia(ctx, 42, time.Hour, time.Now())
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `{"id":42}`, string(payload))

	_, ok, err = s.FreshMedia(ctx, 42, time.Hour, time.Now().Add(2*time.Hour))
	require.NoError(t, err)
	assert.False(t, ok, "an entry older than the TTL must not be used")
}

func TestMediaRejectsBadID(t *testing.T) {
	s, _ := openTemp(t)
	require.Error(t, s.PutMedia(context.Background(), 0, []byte("{}")))
}

func TestPruneMedia(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutMedia(ctx, 1, []byte(`{}`)))
	removed, err := s.PruneMedia(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, int64(1), removed)

	_, _, err = s.Media(ctx, 1)
	require.True(t, errors.Is(err, ErrNotFound))
}

func TestOpenRejectsEmptyPath(t *testing.T) {
	_, err := Open("")
	require.Error(t, err)
}

func TestSchemaVersionGuard(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	require.NoError(t, s.SetMeta(ctx, "schema_version", "99"))

	_, err := Open(filepath.Join(t.TempDir(), "x.db"))
	require.NoError(t, err) // a fresh database is fine

	require.Error(t, s.migrate(ctx))
}
