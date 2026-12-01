// Package titlemap reads the published anime id map and answers the only
// question that matters for identification: given a library id from Jellyfin,
// which AniList entries make up this show, and in which season order.
//
// The map is community maintained (Fribb/anime-lists) and carries
// themoviedb, tvdb, anidb, mal and anilist ids plus the season number each entry
// occupies in the TMDB and TVDB numbering. That last field is what removes the
// guesswork from anime season mapping.
package titlemap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
)

// Serialised entry types: the ones that occupy a season of a series. Movies,
// OVAs and specials share the TMDB id but are not part of the episode chain.
var serialisedTypes = map[string]bool{
	"TV":       true,
	"TV_SHORT": true,
	"ONA":      true,
}

// TMDBID is the theme db id, which the map stores either as a plain number or as
// an object with separate tv and movie ids.
type TMDBID struct {
	TV    int
	Movie int
}

// UnmarshalJSON accepts every shape found in the map: a plain number, an array
// of numbers, or an object with tv and movie ids.
func (t *TMDBID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil
	}

	if b[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(b, &obj); err != nil {
			return fmt.Errorf("titlemap: themoviedb_id object: %w", err)
		}
		tv, err := firstID(obj["tv"])
		if err != nil {
			return err
		}
		movie, err := firstID(obj["movie"])
		if err != nil {
			return err
		}
		t.TV, t.Movie = tv, movie
		return nil
	}

	id, err := firstID(b)
	if err != nil {
		return err
	}
	t.TV = id
	return nil
}

// firstID reads an id that may be stored as a number, an array of numbers or
// null, and returns the first usable value.
func firstID(raw json.RawMessage) (int, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, nil
	}

	if raw[0] == '[' {
		var list []int
		if err := json.Unmarshal(raw, &list); err != nil {
			return 0, fmt.Errorf("titlemap: id array: %w", err)
		}
		if len(list) == 0 {
			return 0, nil
		}
		return list[0], nil
	}

	var number int
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, fmt.Errorf("titlemap: id: %w", err)
	}
	return number, nil
}

// Entry is one line of the map.
type Entry struct {
	Type      string         `json:"type"`
	AniDBID   int            `json:"anidb_id"`
	AniListID int            `json:"anilist_id"`
	MALID     int            `json:"mal_id"`
	TMDB      TMDBID         `json:"themoviedb_id"`
	TVDBID    int            `json:"tvdb_id"`
	Season    map[string]int `json:"season"`
}

// SeasonNumber returns the season this entry occupies in one numbering scheme.
func (e Entry) SeasonNumber(numbering string) (int, bool) {
	if e.Season == nil {
		return 0, false
	}
	season, ok := e.Season[numbering]
	return season, ok
}

// SeasonNumberAny returns the season in the TMDB numbering, falling back to
// TVDB. It reports false when the map does not know.
func (e Entry) SeasonNumberAny() (int, bool) {
	if season, ok := e.SeasonNumber("tmdb"); ok {
		return season, true
	}
	return e.SeasonNumber("tvdb")
}

// Serialised reports whether the entry is part of a series rather than a
// side-story, film or special.
func (e Entry) Serialised() bool { return serialisedTypes[strings.ToUpper(e.Type)] }

// Index is the parsed map, searchable by the ids a library actually stores.
type Index struct {
	byTMDB map[int][]Entry
	byTVDB map[int][]Entry
	count  int
}

// Parse reads the map. A large file is expected; nothing is retained but the
// indexes.
func Parse(r io.Reader) (*Index, error) {
	var entries []Entry
	dec := json.NewDecoder(r)
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("titlemap: decode: %w", err)
	}

	index := &Index{
		byTMDB: make(map[int][]Entry, len(entries)/2),
		byTVDB: make(map[int][]Entry, len(entries)/2),
		count:  len(entries),
	}

	for _, e := range entries {
		if !e.Serialised() || (e.AniListID == 0 && e.MALID == 0) {
			// Some entries carry no AniList id at all; those are resolved later
			// through their MAL id, so they stay only while that id exists.
			continue
		}
		if e.TMDB.TV > 0 {
			index.byTMDB[e.TMDB.TV] = append(index.byTMDB[e.TMDB.TV], e)
		}
		if e.TVDBID > 0 {
			index.byTVDB[e.TVDBID] = append(index.byTVDB[e.TVDBID], e)
		}
	}
	return index, nil
}

// ParseFile reads the map from disk.
func ParseFile(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("titlemap: open %s: %w", path, err)
	}
	defer f.Close()
	return Parse(f)
}

// Len reports how many raw entries the file had.
func (i *Index) Len() int { return i.count }

// ByTMDB returns the serialised entries for a TMDB tv id, ordered by season.
func (i *Index) ByTMDB(id int) []Entry { return order(i.byTMDB[id]) }

// ByTVDB returns the serialised entries for a TVDB id, ordered by season.
func (i *Index) ByTVDB(id int) []Entry { return order(i.byTVDB[id]) }

// order sorts by season so the caller gets the chain in viewing order, and
// removes duplicates while keeping the first occurrence.
func order(entries []Entry) []Entry {
	if len(entries) == 0 {
		return nil
	}

	out := make([]Entry, 0, len(entries))
	seen := make(map[int]bool, len(entries))
	for _, e := range entries {
		key := e.AniListID
		if key == 0 {
			key = -e.MALID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}

	sort.SliceStable(out, func(a, b int) bool {
		seasonA, okA := out[a].SeasonNumberAny()
		seasonB, okB := out[b].SeasonNumberAny()
		switch {
		case okA && !okB:
			return true
		case !okA && okB:
			return false
		case okA && okB && seasonA != seasonB:
			return seasonA < seasonB
		default:
			return out[a].AniListID < out[b].AniListID
		}
	})
	return out
}

// Result is one download attempt.
type Result struct {
	Body        []byte
	ETag        string
	NotModified bool
}

// Fetch downloads the map, honouring a stored ETag so a refresh costs nothing
// when nothing changed.
func Fetch(ctx context.Context, client *http.Client, url, etag string) (Result, error) {
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Result{}, fmt.Errorf("titlemap: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("titlemap: fetch: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		return Result{ETag: etag, NotModified: true}, nil
	case http.StatusOK:
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Result{}, fmt.Errorf("titlemap: fetch returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Result{}, fmt.Errorf("titlemap: read body: %w", err)
	}
	return Result{Body: body, ETag: resp.Header.Get("ETag")}, nil
}
