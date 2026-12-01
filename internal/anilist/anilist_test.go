package anilist

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc, minInterval time.Duration) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client, err := New(srv.URL, 5*time.Second, minInterval)
	require.NoError(t, err)
	return client
}

func TestAiredCount(t *testing.T) {
	tests := []struct {
		name  string
		media Media
		want  int
	}{
		{
			name:  "releasing knows the next episode",
			media: Media{Status: StatusReleasing, Episodes: 24, NextAiringEpisode: &NextAiring{Episode: 13}},
			want:  12,
		},
		{
			name:  "releasing first episode not out yet",
			media: Media{Status: StatusReleasing, Episodes: 12, NextAiringEpisode: &NextAiring{Episode: 1}},
			want:  0,
		},
		{
			name:  "finished aired everything",
			media: Media{Status: StatusFinished, Episodes: 12},
			want:  12,
		},
		{
			name:  "not yet released",
			media: Media{Status: StatusNotYetReleased, Episodes: 12},
			want:  0,
		},
		{
			name:  "unknown episode count falls back to zero",
			media: Media{Status: StatusFinished},
			want:  0,
		},
		{
			name:  "hiatus keeps the known count",
			media: Media{Status: StatusHiatus, Episodes: 10},
			want:  10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.media.AiredCount())
		})
	}
}

func TestTitleDisplay(t *testing.T) {
	both := Title{Romaji: "Sousou no Frieren", English: "Frieren: Beyond Journey's End", Native: "葬送のフリーレン"}
	assert.Equal(t, "Frieren: Beyond Journey's End", both.Display("ru"), "no Russian titles exist, prefer English")
	assert.Equal(t, "Sousou no Frieren", both.Display("ja"))

	onlyRomaji := Title{Romaji: "Mushishi"}
	assert.Equal(t, "Mushishi", onlyRomaji.Display("ru"))
}

func TestFuzzyDateTime(t *testing.T) {
	assert.True(t, FuzzyDate{}.Time().IsZero())
	assert.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), FuzzyDate{Year: 2026, Month: 10}.Time())
	assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), FuzzyDate{Year: 2026, Month: 13}.Time())
}

func TestRelated(t *testing.T) {
	m := Media{}
	m.Relations.Edges = []RelationEdge{
		{RelationType: RelationSequel, Node: &Media{ID: 2}},
		{RelationType: RelationPrequel, Node: &Media{ID: 3}},
		{RelationType: "SIDE_STORY", Node: &Media{ID: 4}},
	}

	sequels := m.Related(RelationSequel)
	require.Len(t, sequels, 1)
	assert.Equal(t, 2, sequels[0].ID)
}

func TestCoverPrefersExtraLarge(t *testing.T) {
	assert.Equal(t, "big", Media{CoverImage: Cover{Large: "small", ExtraLarge: "big"}}.Cover())
	assert.Equal(t, "small", Media{CoverImage: Cover{Large: "small"}}.Cover())
}

const mediaJSON = `{"data":{"Media":{
	"id":154587,"idMal":52991,
	"title":{"romaji":"Sousou no Frieren","english":"Frieren: Beyond Journey's End","native":"葬送のフリーレン"},
	"status":"RELEASING","format":"TV","episodes":28,"seasonYear":2023,
	"startDate":{"year":2023,"month":9,"day":29},
	"coverImage":{"large":"l","extraLarge":"xl"},
	"siteUrl":"https://anilist.co/anime/154587",
	"nextAiringEpisode":{"episode":13,"airingAt":1700000000},
	"relations":{"edges":[{"relationType":"SEQUEL","node":{"id":166873}}]}
}}}`

func TestMediaByID(t *testing.T) {
	var gotBody graphQLRequest

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		io.WriteString(w, mediaJSON)
	}, 0)

	media, err := client.MediaByID(context.Background(), 154587)
	require.NoError(t, err)

	assert.Contains(t, gotBody.Query, "Media(id: $id")
	assert.Equal(t, float64(154587), gotBody.Variables["id"])

	assert.Equal(t, 154587, media.ID)
	assert.Equal(t, 12, media.AiredCount())
	assert.Equal(t, "xl", media.Cover())
	assert.Equal(t, 1, len(media.Related(RelationSequel)))
}

func TestMediaByIDRejectsMissing(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":{"Media":null}}`)
	}, 0)

	_, err := client.MediaByID(context.Background(), 1)
	require.Error(t, err)
}

func TestMediaByMalID(t *testing.T) {
	var gotBody graphQLRequest

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		io.WriteString(w, mediaJSON)
	}, 0)

	media, err := client.MediaByMalID(context.Background(), 52991)
	require.NoError(t, err)

	assert.Contains(t, gotBody.Query, "Media(idMal: $idMal")
	assert.Equal(t, float64(52991), gotBody.Variables["idMal"])
	assert.Equal(t, 154587, media.ID)
}

func TestMediaByMalIDRejectsBadInput(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {}, 0)
	_, err := client.MediaByMalID(context.Background(), 0)
	require.Error(t, err)
}

func TestMediaByIDsChunksAndDeduplicates(t *testing.T) {
	var calls int32

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)

		var req graphQLRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		ids := req.Variables["ids"].([]any)
		assert.LessOrEqual(t, len(ids), maxPerPage)

		items := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			items = append(items, map[string]any{"id": int(id.(float64)), "status": "FINISHED", "episodes": 12})
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"Page": map[string]any{"media": items}},
		}))
	}, 0)

	ids := make([]int, 0, 120)
	for i := 1; i <= 60; i++ {
		ids = append(ids, i)
		ids = append(ids, i) // duplicates must not double the work
	}

	media, err := client.MediaByIDs(context.Background(), ids)
	require.NoError(t, err)
	assert.Len(t, media, 60)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls), "60 unique ids is two pages")
}

func TestSearchRejectsEmptyQuery(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {}, 0)
	_, err := client.Search(context.Background(), "  ", 5)
	require.Error(t, err)
}

func TestGraphQLErrorsAreTyped(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"errors":[{"message":"Invalid id","status":400}]}`)
	}, 0)

	_, err := client.MediaByID(context.Background(), 1)
	require.Error(t, err)

	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	assert.Contains(t, apiErr.Error(), "Invalid id")
}

func TestRateLimitIsRetried(t *testing.T) {
	var calls int32

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"errors":[{"message":"Too Many Requests"}]}`)
			return
		}
		io.WriteString(w, mediaJSON)
	}, 0)

	media, err := client.MediaByID(context.Background(), 154587)
	require.NoError(t, err, "a rate limit must be retried, not surfaced")
	assert.Equal(t, 154587, media.ID)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGivesUp(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"errors":[{"message":"Too Many Requests"}]}`)
	}, 0)
	client.maxRetries = 1

	_, err := client.MediaByID(context.Background(), 1)
	require.Error(t, err)

	var apiErr *APIError
	assert.True(t, errors.As(err, &apiErr))
}

func TestMinimumIntervalIsRespected(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, mediaJSON)
	}, 120*time.Millisecond)

	start := time.Now()
	_, err := client.MediaByID(context.Background(), 1)
	require.NoError(t, err)
	_, err = client.MediaByID(context.Background(), 1)
	require.NoError(t, err)

	assert.GreaterOrEqual(t, time.Since(start), 120*time.Millisecond)
}

func TestRetryDelayHeaders(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Retry-After", "7")
	assert.Equal(t, 7*time.Second, retryDelay(resp))

	resp.Header.Set("Retry-After", "not-a-date")
	resp.Header.Set("X-RateLimit-Reset", "0")
	assert.Equal(t, time.Duration(0), retryDelay(resp))
}

func TestNewValidatesEndpoint(t *testing.T) {
	_, err := New("", time.Second, 0)
	require.Error(t, err)
}
