package jellyfin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client, err := New(srv.URL, "test-key", 5*time.Second)
	require.NoError(t, err)
	return client
}

func TestNewValidatesInput(t *testing.T) {
	_, err := New("", "key", time.Second)
	require.Error(t, err)

	_, err = New("https://media.example.com", "", time.Second)
	require.Error(t, err)

	_, err = New("not a url", "key", time.Second)
	require.Error(t, err)
}

func TestSeriesPaginates(t *testing.T) {
	var seen []string

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/Items", r.URL.Path)
		assert.Equal(t, `MediaBrowser Token="test-key"`, r.Header.Get("Authorization"))
		assert.Equal(t, "lib-1", r.URL.Query().Get("ParentId"))
		assert.Equal(t, "Series", r.URL.Query().Get("IncludeItemTypes"))

		seen = append(seen, r.URL.Query().Get("StartIndex"))
		if r.URL.Query().Get("StartIndex") == "0" {
			io.WriteString(w, `{"Items":[
				{"Id":"a","Name":"Frieren","ProductionYear":2023,"ProviderIds":{"Tmdb":"209867"}},
				{"Id":"b","Name":"Mushishi","ProductionYear":2005,"ProviderIds":{}}],
				"TotalRecordCount":3}`)
			return
		}
		io.WriteString(w, `{"Items":[{"Id":"c","Name":"Monster","ProductionYear":2004,"ProviderIds":{"Tmdb":"30984"}}],"TotalRecordCount":3}`)
	})

	series, err := client.Series(context.Background(), "lib-1")
	require.NoError(t, err)
	require.Len(t, series, 3)
	assert.Equal(t, []string{"0", "2"}, seen)
	assert.Equal(t, "Frieren", series[0].Name)
	assert.Equal(t, "209867", series[0].ProviderID("tmdb"), "provider ids are matched case-insensitively")
	assert.Equal(t, "", series[1].ProviderID("Tmdb"))
}

func TestSeriesStopsOnEmptyPage(t *testing.T) {
	calls := 0
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `{"Items":[],"TotalRecordCount":10}`)
	})

	series, err := client.Series(context.Background(), "lib")
	require.NoError(t, err)
	assert.Empty(t, series)
	assert.Equal(t, 1, calls, "an empty page must end pagination")
}

func TestOwnedEpisodesSkipsSpecialsAndVirtual(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/Shows/s1/Episodes", r.URL.Path)
		io.WriteString(w, `{"Items":[
			{"Id":"1","ParentIndexNumber":1,"IndexNumber":1,"LocationType":"File"},
			{"Id":"2","ParentIndexNumber":1,"IndexNumber":2,"LocationType":"File"},
			{"Id":"3","ParentIndexNumber":2,"IndexNumber":1,"LocationType":"File"},
			{"Id":"4","ParentIndexNumber":0,"IndexNumber":1,"LocationType":"File"},
			{"Id":"5","ParentIndexNumber":1,"IndexNumber":9,"LocationType":"Virtual"}
		],"TotalRecordCount":5}`)
	})

	owned, err := client.OwnedEpisodes(context.Background(), "s1")
	require.NoError(t, err)
	assert.Equal(t, 3, owned)
}

func TestLibrariesAndSeriesContainer(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/Library/VirtualFolders", r.URL.Path)
		io.WriteString(w, `[
			{"Name":"Anime","ItemId":"a","CollectionType":"","Locations":["/hdd-media/anime"]},
			{"Name":"Movies","ItemId":"b","CollectionType":"movies"},
			{"Name":"Series","ItemId":"c","CollectionType":"tvshows"},
			{"Name":"Music","ItemId":"d","CollectionType":"music"}
		]`)
	})

	libs, err := client.Libraries(context.Background())
	require.NoError(t, err)
	require.Len(t, libs, 4)
	assert.True(t, libs[0].IsSeriesContainer(), "a custom library holds series")
	assert.False(t, libs[1].IsSeriesContainer())
	assert.True(t, libs[2].IsSeriesContainer())
	assert.False(t, libs[3].IsSeriesContainer())
}

func TestHTTPErrorCarriesStatus(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"bad key"}`)
	})

	_, err := client.Info(context.Background())
	require.Error(t, err)

	var httpErr *HTTPError
	require.True(t, errors.As(err, &httpErr), "expected a typed error, got %v", err)
	assert.Equal(t, http.StatusUnauthorized, httpErr.Status)
	assert.Contains(t, httpErr.Error(), "bad key")
}

func TestMalformedJSONFails(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Items":`)
	})

	_, err := client.Series(context.Background(), "lib")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode")
}

func TestContextCancellation(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.Series(ctx, "lib")
	require.Error(t, err)
}
