package tracker

import (
	"testing"
	"time"

	"github.com/Mimic890/shirase/internal/anilist"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func node(id int, status string, eps, aired int) Node {
	return Node{
		MediaID:  id,
		Title:    "show",
		Status:   status,
		Episodes: eps,
		Aired:    aired,
	}
}

func kinds(f []Finding) []string {
	out := make([]string, len(f))
	for i := range f {
		out[i] = f[i].Kind
	}
	return out
}

func TestEvaluateFullyOwned(t *testing.T) {
	chain := []Node{
		node(1, anilist.StatusFinished, 12, 12),
		node(2, anilist.StatusFinished, 12, 12),
	}
	assert.Empty(t, Evaluate(chain, 24))
}

func TestEvaluateNewEpisodes(t *testing.T) {
	chain := []Node{node(1, anilist.StatusReleasing, 24, 7)}

	got := Evaluate(chain, 5)
	require.Len(t, got, 1)
	assert.Equal(t, KindEpisodesAired, got[0].Kind)
	assert.Equal(t, 5, got[0].Owned)
	assert.Equal(t, 7, got[0].Aired)
	assert.Equal(t, 24, got[0].Total)
}

func TestEvaluateAbsoluteRunCoversTwoSeasons(t *testing.T) {
	// One absolute run of 24 episodes on disk covers S1 (12) and S2 (12).
	chain := []Node{
		node(1, anilist.StatusFinished, 12, 12),
		node(2, anilist.StatusFinished, 12, 12),
		node(3, anilist.StatusNotYetReleased, 0, 0),
	}

	got := Evaluate(chain, 24)
	require.Len(t, got, 1)
	assert.Equal(t, KindSequelAnnounced, got[0].Kind)
	assert.Equal(t, 3, got[0].MediaID)
	assert.Equal(t, 3, got[0].SeasonIndex)
}

func TestEvaluateSequelPremiere(t *testing.T) {
	chain := []Node{
		node(1, anilist.StatusFinished, 12, 12),
		node(2, anilist.StatusReleasing, 12, 1),
	}

	got := Evaluate(chain, 12)
	require.Len(t, got, 1)
	assert.Equal(t, KindSequelPremiere, got[0].Kind)
	assert.Zero(t, got[0].Owned)
	assert.Equal(t, 1, got[0].Aired)
}

func TestEvaluateSequelAired(t *testing.T) {
	chain := []Node{
		node(1, anilist.StatusFinished, 12, 12),
		node(2, anilist.StatusFinished, 13, 13),
	}

	got := Evaluate(chain, 12)
	require.Len(t, got, 1)
	assert.Equal(t, KindSequelAired, got[0].Kind)
}

func TestEvaluatePartiallyOwnedSequelIsAnEpisodeGap(t *testing.T) {
	chain := []Node{
		node(1, anilist.StatusFinished, 12, 12),
		node(2, anilist.StatusReleasing, 12, 6),
	}

	got := Evaluate(chain, 15)
	require.Len(t, got, 1)
	assert.Equal(t, KindEpisodesAired, got[0].Kind, "a started season is not a sequel event")
	assert.Equal(t, 3, got[0].Owned)
	assert.Equal(t, 6, got[0].Aired)
}

func TestEvaluateIgnoresUnreleasedRoot(t *testing.T) {
	chain := []Node{node(1, anilist.StatusNotYetReleased, 0, 0)}
	assert.Empty(t, Evaluate(chain, 0))
}

func TestEvaluateUnknownEpisodeCountUsesAired(t *testing.T) {
	chain := []Node{node(1, anilist.StatusReleasing, 0, 4)}

	got := Evaluate(chain, 2)
	require.Len(t, got, 1)
	assert.Equal(t, 4, got[0].Total)
}

func TestEvaluateIgnoresVirtualOverflow(t *testing.T) {
	// Owned larger than what aired: an extra file on disk must not invent news.
	chain := []Node{node(1, anilist.StatusFinished, 12, 12)}
	assert.Empty(t, Evaluate(chain, 14))
}

func TestEvaluateNoChain(t *testing.T) {
	assert.Empty(t, Evaluate(nil, 10))
}

func TestSerialised(t *testing.T) {
	for _, format := range []string{"TV", "TV_SHORT", "ONA"} {
		assert.True(t, Serialised(format), format)
	}
	for _, format := range []string{"MOVIE", "OVA", "SPECIAL", "MUSIC", ""} {
		assert.False(t, Serialised(format), format)
	}
}

func TestDedupeKeyIgnoresTitleButTracksCount(t *testing.T) {
	first := Finding{Kind: KindEpisodesAired, SeasonIndex: 2, Aired: 13, Title: "A"}
	same := Finding{Kind: KindEpisodesAired, SeasonIndex: 2, Aired: 13, Title: "renamed"}
	later := Finding{Kind: KindEpisodesAired, SeasonIndex: 2, Aired: 14, Title: "A"}

	assert.Equal(t, first.DedupeKey(), same.DedupeKey())
	assert.NotEqual(t, first.DedupeKey(), later.DedupeKey())
}

func media(id int, status string, eps int, year int, month time.Month) anilist.Media {
	return anilist.Media{
		ID:        id,
		Title:     anilist.Title{Romaji: "show"},
		Status:    status,
		Episodes:  eps,
		StartDate: anilist.FuzzyDate{Year: year, Month: int(month)},
	}
}

func TestFromMediaOrdersBySeason(t *testing.T) {
	items := []anilist.Media{
		media(3, anilist.StatusFinished, 12, 2022, time.April),
		media(1, anilist.StatusFinished, 12, 2020, time.January),
		media(2, anilist.StatusFinished, 12, 2021, time.July),
	}
	placement := map[int]Placement{
		1: {Season: 1, HasSeason: true},
		2: {Season: 2, HasSeason: true},
		3: {Season: 3, HasSeason: true},
	}

	nodes := FromMedia(items, placement)
	require.Len(t, nodes, 3)
	assert.Equal(t, []int{1, 2, 3}, []int{nodes[0].MediaID, nodes[1].MediaID, nodes[2].MediaID})
}

func TestFromMediaOrdersSplitCoursByDate(t *testing.T) {
	// Two entries in the same season: part 1 first, part 2 second.
	items := []anilist.Media{
		media(20, anilist.StatusFinished, 10, 2019, time.July),
		media(10, anilist.StatusFinished, 12, 2019, time.April),
	}
	placement := map[int]Placement{
		10: {Season: 3, HasSeason: true},
		20: {Season: 3, HasSeason: true},
	}

	nodes := FromMedia(items, placement)
	require.Len(t, nodes, 2)
	assert.Equal(t, 10, nodes[0].MediaID)
	assert.Equal(t, 20, nodes[1].MediaID)
}

func TestFromMediaPutsUnknownSeasonsLast(t *testing.T) {
	items := []anilist.Media{
		media(1, anilist.StatusFinished, 12, 2020, time.January),
		media(2, anilist.StatusFinished, 12, 2019, time.January),
	}
	placement := map[int]Placement{1: {Season: 1, HasSeason: true}}

	nodes := FromMedia(items, placement)
	require.Len(t, nodes, 2)
	assert.Equal(t, 1, nodes[0].MediaID)
	assert.False(t, nodes[1].HasSeason)
}

func TestFromMediaSkipsEmptyEntries(t *testing.T) {
	assert.Empty(t, FromMedia([]anilist.Media{{}}, nil))
}

func TestFromMediaFillsFields(t *testing.T) {
	item := media(5, anilist.StatusReleasing, 24, 2024, time.October)
	item.NextAiringEpisode = &anilist.NextAiring{Episode: 7}
	item.CoverImage.ExtraLarge = "cover"
	item.SiteURL = "https://anilist.co/anime/5"

	nodes := FromMedia([]anilist.Media{item}, nil)
	require.Len(t, nodes, 1)

	assert.Equal(t, "show", nodes[0].Title)
	assert.Equal(t, 6, nodes[0].Aired)
	assert.Equal(t, 24, nodes[0].Episodes)
	assert.Equal(t, "cover", nodes[0].CoverURL)
	assert.Equal(t, time.Date(2024, 10, 1, 0, 0, 0, 0, time.UTC), nodes[0].StartDate)
}
