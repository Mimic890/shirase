// Package match decides which AniList entries a library series is.
//
// The order is deliberate: an explicit decision first, then the published id
// map, then an id the library already carries, and only as a last resort a
// title search. A wrong match produces permanently wrong emails, so anything
// less than confident is reported instead of guessed.
package match

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Mimic890/shirase/internal/anilist"
	"github.com/Mimic890/shirase/internal/titlemap"
)

// Source says how a result was obtained, which is useful in logs and in the
// ambiguous report.
type Source string

// Resolution sources.
const (
	SourcePinned  Source = "pinned"
	SourceTMDB    Source = "tmdb"
	SourceTVDB    Source = "tvdb"
	SourceAniList Source = "anilist"
	SourceSearch  Source = "search"
	SourceNone    Source = "none"
)

// Series is what a library knows about one show. It is a plain struct rather
// than the client's type so this package stays free of transport concerns.
type Series struct {
	ID       string
	Name     string
	Year     int
	Episodes int // real episodes on disk
	TMDB     int
	TVDB     int
	AniList  int
}

// ChainEntry is one AniList entry in the chain, with the season it belongs to
// when the map knows.
type ChainEntry struct {
	AniListID int
	Season    int
	HasSeason bool
}

// Result is the outcome of one resolution.
type Result struct {
	Source     Source
	Chain      []ChainEntry
	Confidence float64
	Matched    bool
}

// Index is the id map, narrowed to what this package needs.
type Index interface {
	ByTMDB(id int) []titlemap.Entry
	ByTVDB(id int) []titlemap.Entry
}

// Searcher performs the fallback lookup.
type Searcher interface {
	Search(ctx context.Context, query string, limit int) ([]anilist.Media, error)
}

// Pins reads manual decisions.
type Pins interface {
	Pin(ctx context.Context, jellyfinID string) (int, bool, error)
}

// MALResolver turns a MyAnimeList id into an AniList entry, for the map lines
// that carry only the former.
type MALResolver interface {
	MediaByMalID(ctx context.Context, malID int) (anilist.Media, error)
}

// maxChain caps a chain. An anime series with more than twelve entries is either
// misidentified or not something this service should guess at.
const maxChain = 12

// Resolver resolves a series to a chain.
type Resolver struct {
	Index         Index
	Searcher      Searcher
	Pins          Pins
	MAL           MALResolver
	MinConfidence float64
}

// New builds a resolver, applying the default threshold when none is given.
func New(index Index, searcher Searcher, pins Pins, minConfidence float64) *Resolver {
	if minConfidence <= 0 {
		minConfidence = 0.85
	}
	return &Resolver{Index: index, Searcher: searcher, Pins: pins, MinConfidence: minConfidence}
}

// Resolve runs the resolution order and never returns an error for "I do not
// know" - that is a normal, reportable outcome.
func (r *Resolver) Resolve(ctx context.Context, s Series) (Result, error) {
	if r.Pins != nil {
		if id, ok, err := r.Pins.Pin(ctx, s.ID); err != nil {
			return Result{}, err
		} else if ok {
			return Result{
				Source:     SourcePinned,
				Chain:      []ChainEntry{{AniListID: id}},
				Confidence: 1,
				Matched:    true,
			}, nil
		}
	}

	if r.Index != nil {
		if entries := r.Index.ByTMDB(s.TMDB); len(entries) > 0 {
			return r.chain(ctx, SourceTMDB, entries)
		}
		if entries := r.Index.ByTVDB(s.TVDB); len(entries) > 0 {
			return r.chain(ctx, SourceTVDB, entries)
		}
	}

	if s.AniList > 0 {
		return Result{
			Source:     SourceAniList,
			Chain:      []ChainEntry{{AniListID: s.AniList}},
			Confidence: 1,
			Matched:    true,
		}, nil
	}

	return r.search(ctx, s)
}

// search scores candidates and accepts the best one only above the threshold.
func (r *Resolver) search(ctx context.Context, s Series) (Result, error) {
	if r.Searcher == nil || strings.TrimSpace(s.Name) == "" {
		return Result{Source: SourceNone}, nil
	}

	candidates, err := r.Searcher.Search(ctx, s.Name, 5)
	if err != nil {
		return Result{}, fmt.Errorf("match: search %q: %w", s.Name, err)
	}
	if len(candidates) == 0 {
		return Result{Source: SourceNone}, nil
	}

	best, bestScore := anilist.Media{}, 0.0
	for _, candidate := range candidates {
		if score := Score(s, candidate); score > bestScore {
			best, bestScore = candidate, score
		}
	}

	result := Result{
		Source:     SourceSearch,
		Chain:      []ChainEntry{{AniListID: best.ID}},
		Confidence: bestScore,
	}
	result.Matched = bestScore >= r.MinConfidence
	return result, nil
}

// chain turns map entries into a chain, resolving the entries that carry only a
// MAL id. The map already returns them in season order, and a chain longer than
// maxChain is truncated rather than trusted.
func (r *Resolver) chain(ctx context.Context, source Source, entries []titlemap.Entry) (Result, error) {
	chain := make([]ChainEntry, 0, len(entries))
	seen := make(map[int]bool, len(entries))

	for _, e := range entries {
		id := e.AniListID

		if id == 0 {
			if r.MAL == nil || e.MALID == 0 {
				continue
			}
			media, err := r.MAL.MediaByMalID(ctx, e.MALID)
			if err != nil {
				return Result{Source: source}, fmt.Errorf("match: resolve mal %d: %w", e.MALID, err)
			}
			id = media.ID
		}

		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true

		season, hasSeason := e.SeasonNumberAny()
		if hasSeason && season <= 0 {
			// Season 0 is the specials bucket. Jellyfin excludes it from the
			// owned count, so keeping it here would shift every later season.
			continue
		}
		chain = append(chain, ChainEntry{AniListID: id, Season: season, HasSeason: hasSeason})
		if len(chain) == maxChain {
			break
		}
	}

	return Result{Source: source, Chain: chain, Confidence: 1, Matched: len(chain) > 0}, nil
}

// Score rates how plausibly a search hit is the series asked about. It is a pure
// function so the weighting can be tested without a network.
func Score(s Series, m anilist.Media) float64 {
	title := bestTitleScore(s.Name, []string{m.Title.Romaji, m.Title.English, m.Title.Native})
	year := yearScore(s.Year, m.StartDate.Year)
	episodes := episodeScore(s.Episodes, m.Episodes)

	score := 0.70*title + 0.15*year + 0.15*episodes
	return clamp(score)
}

// bestTitleScore takes the closest of the available names.
func bestTitleScore(want string, candidates []string) float64 {
	best := 0.0
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if score := titleSimilarity(want, candidate); score > best {
			best = score
		}
	}
	return best
}

// titleSimilarity measures token overlap, with a bonus for one name containing
// the other, which covers "Frieren" vs "Sousou no Frieren".
func titleSimilarity(a, b string) float64 {
	na, nb := Normalize(a), Normalize(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1
	}

	tokensA := strings.Fields(na)
	tokensB := strings.Fields(nb)

	overlap := dice(tokensA, tokensB)
	switch {
	case strings.Contains(na, nb), strings.Contains(nb, na):
		overlap = max(overlap, 0.9)
	}
	return overlap
}

// dice is the Sørensen-Dice coefficient over token sets.
func dice(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}

	setA := make(map[string]bool, len(a))
	for _, token := range a {
		setA[token] = true
	}
	setB := make(map[string]bool, len(b))
	for _, token := range b {
		setB[token] = true
	}

	shared := 0
	for token := range setA {
		if setB[token] {
			shared++
		}
	}
	return 2 * float64(shared) / float64(len(setA)+len(setB))
}

// Normalize lowercases and reduces a name to space separated words, dropping
// punctuation and diacritics that differ between transliterations.
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	lastSpace := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '\'' || r == '\u2019':
			// Apostrophes join instead of separating: "Journey's" is one word.
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(foldDiacritic(r))
			lastSpace = false
		default:
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// foldDiacritic maps the characters that actually differ between romanisations.
func foldDiacritic(r rune) rune {
	switch r {
	case 'ā', 'á', 'à', 'â', 'ä', 'ã':
		return 'a'
	case 'ē', 'é', 'è', 'ê', 'ë':
		return 'e'
	case 'ī', 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'ō', 'ó', 'ò', 'ô', 'ö', 'õ':
		return 'o'
	case 'ū', 'ú', 'ù', 'û', 'ü':
		return 'u'
	default:
		return r
	}
}

func yearScore(have, candidate int) float64 {
	switch {
	case have == 0 || candidate == 0:
		return 0.5 // unknown on either side: neither a reason to accept nor to reject
	case have == candidate:
		return 1
	case abs(have-candidate) <= 1:
		return 0.6
	default:
		return 0.1
	}
}

func episodeScore(have, candidate int) float64 {
	switch {
	case have == 0 || candidate == 0:
		return 0.5
	case have == candidate:
		return 1
	case abs(have-candidate) <= 1:
		return 0.7
	default:
		return 0.25
	}
}

func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// SortChain orders entries by season, keeping unknown seasons last and stable.
func SortChain(chain []ChainEntry) []ChainEntry {
	sort.SliceStable(chain, func(i, j int) bool {
		a, b := chain[i], chain[j]
		switch {
		case a.HasSeason && !b.HasSeason:
			return true
		case !a.HasSeason && b.HasSeason:
			return false
		case a.HasSeason && b.HasSeason && a.Season != b.Season:
			return a.Season < b.Season
		default:
			return a.AniListID < b.AniListID
		}
	})
	return chain
}
