package titlemap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fixture = `[
	{"type":"TV","anilist_id":143338,"mal_id":50739,"themoviedb_id":{"tv":154743},"tvdb_id":424536,"season":{"tvdb":1,"tmdb":1}},
	{"type":"TV","anilist_id":170019,"mal_id":56876,"themoviedb_id":{"tv":154743},"tvdb_id":440000,"season":{"tvdb":2,"tmdb":2}},
	{"type":"SPECIAL","anilist_id":999001,"themoviedb_id":{"tv":154743},"season":{"tmdb":0}},
	{"type":"MOVIE","anilist_id":999002,"themoviedb_id":{"tv":154743}},
	{"type":"TV","anilist_id":16498,"mal_id":16498,"themoviedb_id":1429,"tvdb_id":267440,"season":{"tvdb":1,"tmdb":1}},
	{"type":"OVA","anilist_id":18397,"themoviedb_id":{"tv":1429},"season":{"tmdb":0}},
	{"type":"TV","anilist_id":0,"mal_id":0,"themoviedb_id":{"tv":999},"season":{"tmdb":1}}
]`

func parseFixture(t *testing.T) *Index {
	t.Helper()
	idx, err := Parse(strings.NewReader(fixture))
	require.NoError(t, err)
	return idx
}

func TestParseCountsEveryEntry(t *testing.T) {
	idx := parseFixture(t)
	assert.Equal(t, 7, idx.Len())
}

func TestByTMDBReturnsOnlySerialisedEntries(t *testing.T) {
	idx := parseFixture(t)
	entries := idx.ByTMDB(154743)

	require.Len(t, entries, 2, "a special and a movie must not join the chain")
	assert.Equal(t, 143338, entries[0].AniListID)
	assert.Equal(t, 170019, entries[1].AniListID)
}

func TestByTMDBOrdersBySeason(t *testing.T) {
	idx, err := Parse(strings.NewReader(`[
		{"type":"TV","anilist_id":30,"themoviedb_id":{"tv":5},"season":{"tmdb":3}},
		{"type":"TV","anilist_id":10,"themoviedb_id":{"tv":5},"season":{"tmdb":1}},
		{"type":"TV","anilist_id":20,"themoviedb_id":{"tv":5},"season":{"tmdb":2}}
	]`))
	require.NoError(t, err)

	entries := idx.ByTMDB(5)
	require.Len(t, entries, 3)
	assert.Equal(t, []int{10, 20, 30}, []int{entries[0].AniListID, entries[1].AniListID, entries[2].AniListID})
}

func TestByTMDBFallsBackToTVDBSeason(t *testing.T) {
	idx, err := Parse(strings.NewReader(`[
		{"type":"TV","anilist_id":1,"themoviedb_id":{"tv":7},"season":{"tvdb":2}}
	]`))
	require.NoError(t, err)

	entries := idx.ByTMDB(7)
	require.Len(t, entries, 1)
	season, ok := entries[0].SeasonNumberAny()
	assert.True(t, ok)
	assert.Equal(t, 2, season)
}

func TestByTVDB(t *testing.T) {
	idx := parseFixture(t)
	entries := idx.ByTVDB(267440)

	require.Len(t, entries, 1)
	assert.Equal(t, 16498, entries[0].AniListID)
}

func TestUnknownIDReturnsNothing(t *testing.T) {
	idx := parseFixture(t)
	assert.Empty(t, idx.ByTMDB(123456))
	assert.Empty(t, idx.ByTVDB(0))
}

func TestEntriesWithoutAnyIDAreDropped(t *testing.T) {
	idx := parseFixture(t)
	assert.Empty(t, idx.ByTMDB(999), "an entry with no AniList and no MAL id is useless here")
}

func TestEntriesWithOnlyMALIDAreKept(t *testing.T) {
	idx, err := Parse(strings.NewReader(`[
		{"type":"TV","anilist_id":0,"mal_id":8861,"themoviedb_id":{"tv":68005},"season":{"tmdb":1}}
	]`))
	require.NoError(t, err)

	entries := idx.ByTMDB(68005)
	require.Len(t, entries, 1)
	assert.Zero(t, entries[0].AniListID)
	assert.Equal(t, 8861, entries[0].MALID)
}

func TestTMDBIDUnmarshalShapes(t *testing.T) {
	var object TMDBID
	require.NoError(t, json.Unmarshal([]byte(`{"tv":42,"movie":43}`), &object))
	assert.Equal(t, TMDBID{TV: 42, Movie: 43}, object)

	var number TMDBID
	require.NoError(t, json.Unmarshal([]byte(`1429`), &number))
	assert.Equal(t, 1429, number.TV)

	var null TMDBID
	require.NoError(t, json.Unmarshal([]byte(`null`), &null))
	assert.Zero(t, null.TV)
}

func TestTMDBIDAcceptsArrays(t *testing.T) {
	var object TMDBID
	require.NoError(t, json.Unmarshal([]byte(`{"tv":[12,13],"movie":[14]}`), &object))
	assert.Equal(t, 12, object.TV)
	assert.Equal(t, 14, object.Movie)

	var bare TMDBID
	require.NoError(t, json.Unmarshal([]byte(`[7,8]`), &bare))
	assert.Equal(t, 7, bare.TV)
}

func TestParseRejectsGarbage(t *testing.T) {
	_, err := Parse(strings.NewReader(`{"not":"a list"}`))
	require.Error(t, err)
}

func TestFetchStoresETagAndHandlesNotModified(t *testing.T) {
	var sawIfNoneMatch string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawIfNoneMatch = r.Header.Get("If-None-Match")
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}

	first, err := Fetch(context.Background(), client, srv.URL, "")
	require.NoError(t, err)
	assert.False(t, first.NotModified)
	assert.Equal(t, `"v1"`, first.ETag)
	assert.Empty(t, sawIfNoneMatch)

	second, err := Fetch(context.Background(), client, srv.URL, first.ETag)
	require.NoError(t, err)
	assert.True(t, second.NotModified)
	assert.Equal(t, `"v1"`, sawIfNoneMatch)
}

func TestFetchReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom"))
	}))
	defer srv.Close()

	_, err := Fetch(context.Background(), nil, srv.URL, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}
