package match

import (
	"context"
	"errors"
	"testing"

	"github.com/Mimic890/shirase/internal/anilist"
	"github.com/Mimic890/shirase/internal/titlemap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeIndex answers from a fixed table.
type fakeIndex struct {
	tmdb map[int][]titlemap.Entry
	tvdb map[int][]titlemap.Entry
}

func (f fakeIndex) ByTMDB(id int) []titlemap.Entry { return f.tmdb[id] }
func (f fakeIndex) ByTVDB(id int) []titlemap.Entry { return f.tvdb[id] }

type fakePins struct {
	id int
	ok bool
}

func (f fakePins) Pin(ctx context.Context, jellyfinID string) (int, bool, error) {
	return f.id, f.ok, nil
}

type fakeSearcher struct {
	results []anilist.Media
	err     error
	query   string
}

func (f *fakeSearcher) Search(ctx context.Context, query string, limit int) ([]anilist.Media, error) {
	f.query = query
	return f.results, f.err
}

func entry(anilistID, season int) titlemap.Entry {
	return titlemap.Entry{
		Type:      "TV",
		AniListID: anilistID,
		Season:    map[string]int{"tmdb": season},
	}
}

func TestResolvePrefersPin(t *testing.T) {
	r := New(fakeIndex{tmdb: map[int][]titlemap.Entry{1: {entry(100, 1)}}}, nil, fakePins{id: 777, ok: true}, 0)

	result, err := r.Resolve(context.Background(), Series{ID: "abc", TMDB: 1})
	require.NoError(t, err)

	assert.True(t, result.Matched)
	assert.Equal(t, SourcePinned, result.Source)
	require.Len(t, result.Chain, 1)
	assert.Equal(t, 777, result.Chain[0].AniListID)
}

func TestResolveFallsThroughWithoutPin(t *testing.T) {
	r := New(fakeIndex{tmdb: map[int][]titlemap.Entry{1: {entry(100, 1)}}}, nil, fakePins{ok: false}, 0)

	result, err := r.Resolve(context.Background(), Series{ID: "abc", TMDB: 1})
	require.NoError(t, err)
	assert.Equal(t, SourceTMDB, result.Source)
}

func TestResolveBuildsChainFromTMDB(t *testing.T) {
	idx := fakeIndex{tmdb: map[int][]titlemap.Entry{
		154743: {entry(143338, 1), entry(170019, 2)},
	}}
	r := New(idx, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{Name: "Ангел по соседству", TMDB: 154743})
	require.NoError(t, err)

	assert.True(t, result.Matched)
	assert.Equal(t, SourceTMDB, result.Source)
	require.Len(t, result.Chain, 2)
	assert.Equal(t, 143338, result.Chain[0].AniListID)
	assert.Equal(t, 2, result.Chain[1].Season)
	assert.True(t, result.Chain[1].HasSeason)
}

func TestResolveFallsBackToTVDB(t *testing.T) {
	idx := fakeIndex{tvdb: map[int][]titlemap.Entry{267440: {entry(16498, 1)}}}
	r := New(idx, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{TVDB: 267440})
	require.NoError(t, err)
	assert.Equal(t, SourceTVDB, result.Source)
	assert.True(t, result.Matched)
}

func TestResolveUsesLibraryAniListID(t *testing.T) {
	r := New(fakeIndex{}, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{AniList: 154587})
	require.NoError(t, err)
	assert.Equal(t, SourceAniList, result.Source)
	assert.Equal(t, 154587, result.Chain[0].AniListID)
}

func TestResolveSearchAcceptsConfidentHit(t *testing.T) {
	searcher := &fakeSearcher{results: []anilist.Media{{
		ID:        154587,
		Title:     anilist.Title{Romaji: "Sousou no Frieren", English: "Frieren: Beyond Journey's End"},
		Episodes:  28,
		StartDate: anilist.FuzzyDate{Year: 2023},
	}}}
	r := New(fakeIndex{}, searcher, nil, 0.85)

	result, err := r.Resolve(context.Background(), Series{Name: "Frieren: Beyond Journey's End", Year: 2023, Episodes: 28})
	require.NoError(t, err)

	assert.Equal(t, SourceSearch, result.Source)
	assert.True(t, result.Matched)
	assert.Equal(t, 154587, result.Chain[0].AniListID)
	assert.GreaterOrEqual(t, result.Confidence, 0.85)
}

func TestResolveSearchRejectsWeakHit(t *testing.T) {
	searcher := &fakeSearcher{results: []anilist.Media{{
		ID:        1,
		Title:     anilist.Title{Romaji: "Something Else Entirely"},
		Episodes:  12,
		StartDate: anilist.FuzzyDate{Year: 1999},
	}}}
	r := New(fakeIndex{}, searcher, nil, 0.85)

	result, err := r.Resolve(context.Background(), Series{Name: "Ангел по соседству", Year: 2026, Episodes: 12})
	require.NoError(t, err)

	assert.False(t, result.Matched, "a Cyrillic title must not silently match an unrelated show")
	assert.Equal(t, SourceSearch, result.Source)
	assert.NotEmpty(t, result.Chain)
}

func TestResolveWithoutAnyInformation(t *testing.T) {
	r := New(fakeIndex{}, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{Name: ""})
	require.NoError(t, err)
	assert.False(t, result.Matched)
	assert.Equal(t, SourceNone, result.Source)
	assert.Empty(t, result.Chain)
}

func TestResolveSearchErrorIsReturned(t *testing.T) {
	searcher := &fakeSearcher{err: errors.New("network down")}
	r := New(fakeIndex{}, searcher, nil, 0)

	_, err := r.Resolve(context.Background(), Series{Name: "Frieren"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "network down")
}

func TestSearchIsNotCalledWhenMapResolves(t *testing.T) {
	searcher := &fakeSearcher{}
	r := New(fakeIndex{tmdb: map[int][]titlemap.Entry{5: {entry(42, 1)}}}, searcher, nil, 0)

	_, err := r.Resolve(context.Background(), Series{Name: "Anything", TMDB: 5})
	require.NoError(t, err)
	assert.Empty(t, searcher.query, "the map must answer without a request")
}

func TestChainIsCapped(t *testing.T) {
	entries := make([]titlemap.Entry, 0, 30)
	for i := 1; i <= 30; i++ {
		entries = append(entries, entry(1000+i, i))
	}
	r := New(fakeIndex{tmdb: map[int][]titlemap.Entry{9: entries}}, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{TMDB: 9})
	require.NoError(t, err)
	assert.Len(t, result.Chain, maxChain)
}

// fakeMAL pretends an AniList lookup by MyAnimeList id.
type fakeMAL struct {
	id  int
	err error
}

func (f fakeMAL) MediaByMalID(ctx context.Context, malID int) (anilist.Media, error) {
	if f.err != nil {
		return anilist.Media{}, f.err
	}
	return anilist.Media{ID: f.id}, nil
}

func TestResolveFillsEntriesThatOnlyHaveAMALID(t *testing.T) {
	idx := fakeIndex{tmdb: map[int][]titlemap.Entry{
		68005: {{Type: "TV", MALID: 8861, Season: map[string]int{"tmdb": 1}}},
	}}
	r := New(idx, nil, nil, 0)
	r.MAL = fakeMAL{id: 50330}

	result, err := r.Resolve(context.Background(), Series{Name: "Связанные небом", TMDB: 68005})
	require.NoError(t, err)

	assert.True(t, result.Matched)
	require.Len(t, result.Chain, 1)
	assert.Equal(t, 50330, result.Chain[0].AniListID)
}

func TestResolveReportsMALLookupFailure(t *testing.T) {
	idx := fakeIndex{tmdb: map[int][]titlemap.Entry{
		68005: {{Type: "TV", MALID: 8861}},
	}}
	r := New(idx, nil, nil, 0)
	r.MAL = fakeMAL{err: errors.New("anilist down")}

	_, err := r.Resolve(context.Background(), Series{TMDB: 68005})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "anilist down")
}

func TestResolveWithoutMALResolverSkipsSuchEntries(t *testing.T) {
	idx := fakeIndex{tmdb: map[int][]titlemap.Entry{
		68005: {{Type: "TV", MALID: 8861}},
	}}
	r := New(idx, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{TMDB: 68005})
	require.NoError(t, err)
	assert.False(t, result.Matched, "without a way to resolve MAL ids, an empty chain is honest")
	assert.Empty(t, result.Chain)
}

func TestChainSkipsSpecialsBucket(t *testing.T) {
	idx := fakeIndex{tmdb: map[int][]titlemap.Entry{
		5: {
			{Type: "TV", AniListID: 10, Season: map[string]int{"tmdb": 0}},
			{Type: "TV", AniListID: 20, Season: map[string]int{"tmdb": 1}},
		},
	}}
	r := New(idx, nil, nil, 0)

	result, err := r.Resolve(context.Background(), Series{TMDB: 5})
	require.NoError(t, err)
	require.Len(t, result.Chain, 1, "season 0 is specials and must not consume owned episodes")
	assert.Equal(t, 20, result.Chain[0].AniListID)
}

func TestNormalize(t *testing.T) {
	assert.Equal(t, "sousou no frieren", Normalize("Sousou no Frieren"))
	assert.Equal(t, "frieren beyond journeys end", Normalize("Frieren: Beyond Journey's End!"))
	assert.Equal(t, "shingeki no kyojin", Normalize("Shingeki  no  Kyōjin"))
	assert.Equal(t, "", Normalize("---"))
}

func TestScoreWeights(t *testing.T) {
	series := Series{Name: "Frieren: Beyond Journey's End", Year: 2023, Episodes: 28}

	exact := anilist.Media{
		Title:     anilist.Title{English: "Frieren: Beyond Journey's End"},
		StartDate: anilist.FuzzyDate{Year: 2023},
		Episodes:  28,
	}
	assert.Greater(t, Score(series, exact), 0.95)

	wrongYear := anilist.Media{
		Title:     anilist.Title{English: "Frieren: Beyond Journey's End"},
		StartDate: anilist.FuzzyDate{Year: 1999},
		Episodes:  12,
	}
	assert.Less(t, Score(series, wrongYear), Score(series, exact))

	other := anilist.Media{Title: anilist.Title{English: "Naruto"}, Episodes: 220}
	assert.Less(t, Score(series, other), 0.4)
}

func TestPartialTitleStillScoresHigh(t *testing.T) {
	series := Series{Name: "Frieren"}
	media := anilist.Media{Title: anilist.Title{Romaji: "Sousou no Frieren"}}
	assert.Greater(t, Score(series, media), 0.6)
}

func TestSortChainKeepsKnownSeasonsFirst(t *testing.T) {
	chain := []ChainEntry{
		{AniListID: 3},
		{AniListID: 2, Season: 2, HasSeason: true},
		{AniListID: 1, Season: 1, HasSeason: true},
	}
	sorted := SortChain(chain)

	assert.Equal(t, []int{1, 2, 3}, []int{sorted[0].AniListID, sorted[1].AniListID, sorted[2].AniListID})
}
