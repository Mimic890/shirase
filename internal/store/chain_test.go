package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPutChainReplacesTheWholeChain(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutChain(ctx, "title-1", []ChainEntry{
		{AniListID: 100, Season: 1, HasSeason: true},
		{AniListID: 200, Season: 2, HasSeason: true},
	}))
	require.NoError(t, s.PutChain(ctx, "title-1", []ChainEntry{
		{AniListID: 300, Season: 1, HasSeason: true},
	}))

	chain, err := s.Chain(ctx, "title-1")
	require.NoError(t, err)
	require.Len(t, chain, 1, "a rescan must replace, not append")
	assert.Equal(t, 300, chain[0].AniListID)
}

func TestChainPreservesOrderAndFlags(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutChain(ctx, "t", []ChainEntry{
		{AniListID: 10, Season: 1, HasSeason: true},
		{AniListID: 20, Season: 2, HasSeason: true},
		{AniListID: 30},
	}))

	chain, err := s.Chain(ctx, "t")
	require.NoError(t, err)
	require.Len(t, chain, 3)

	assert.Equal(t, []int{10, 20, 30}, []int{chain[0].AniListID, chain[1].AniListID, chain[2].AniListID})
	assert.True(t, chain[0].HasSeason)
	assert.Equal(t, 2, chain[1].Season)
	assert.False(t, chain[2].HasSeason, "an entry without a known season must round-trip as unknown")
}

func TestChainOfUnknownTitleIsEmpty(t *testing.T) {
	s, _ := openTemp(t)
	chain, err := s.Chain(context.Background(), "nope")
	require.NoError(t, err)
	assert.Empty(t, chain)
}

func TestPutChainRequiresTitle(t *testing.T) {
	s, _ := openTemp(t)
	require.Error(t, s.PutChain(context.Background(), "", nil))
}

func TestPutChainWithEmptyListClearsIt(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutChain(ctx, "t", []ChainEntry{{AniListID: 1}}))
	require.NoError(t, s.PutChain(ctx, "t", nil))

	chain, err := s.Chain(ctx, "t")
	require.NoError(t, err)
	assert.Empty(t, chain)

	ids, err := s.TitlesWithChain(ctx)
	require.NoError(t, err)
	assert.Empty(t, ids)
}

func TestTitlesWithChainListsEachTitleOnce(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutChain(ctx, "b", []ChainEntry{{AniListID: 1}, {AniListID: 2}}))
	require.NoError(t, s.PutChain(ctx, "a", []ChainEntry{{AniListID: 3}}))

	ids, err := s.TitlesWithChain(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, ids)
}

func TestDeletingATitleRemovesItsChain(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()

	require.NoError(t, s.PutTitle(ctx, Title{ID: "t", Name: "A"}))
	require.NoError(t, s.PutChain(ctx, "t", []ChainEntry{{AniListID: 1}}))
	require.NoError(t, s.DeleteTitle(ctx, "t"))

	ids, err := s.TitlesWithChain(ctx)
	require.NoError(t, err)
	assert.Empty(t, ids)
}
