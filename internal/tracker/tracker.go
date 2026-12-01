// Package tracker turns "what exists" into "what is news for this library".
//
// Everything here is a pure function over plain structs: no clock, no network,
// no database. That is what makes the interesting part of the service testable.
package tracker

import (
	"fmt"
	"sort"
	"time"

	"github.com/Mimic890/shirase/internal/anilist"
)

// Event kinds. They are also the dedupe dimension, so they must stay stable.
const (
	KindEpisodesAired   = "episodes_aired"
	KindSequelAnnounced = "sequel_announced"
	KindSequelPremiere  = "sequel_premiere"
	KindSequelAired     = "sequel_aired"
)

// Placement is what the id map says about one AniList entry: which season of the
// library series it occupies. A missing season means the map does not know.
type Placement struct {
	Season    int
	HasSeason bool
}

// Node is one entry of a season chain, ordered by season.
type Node struct {
	MediaID   int
	Title     string
	Status    string
	Format    string
	Episodes  int
	Aired     int
	Season    int
	HasSeason bool
	StartDate time.Time
	CoverURL  string
	SiteURL   string
}

// Finding is one piece of news.
type Finding struct {
	Kind        string
	MediaID     int
	Title       string
	SeasonIndex int // 1-based position in the chain
	Owned       int
	Aired       int
	Total       int
	AirDate     time.Time
	CoverURL    string
	SiteURL     string
}

// Serialised reports whether a format occupies a season of a series, as opposed
// to a film, OVA or special attached to it.
func Serialised(format string) bool {
	switch format {
	case "TV", "TV_SHORT", "ONA":
		return true
	default:
		return false
	}
}

// DedupeKey identifies one piece of news so it is reported exactly once.
//
// The aired count is part of the key: "12 of 13" and "12 of 14" are different
// news, while the same pair seen twice is the same news.
func (f Finding) DedupeKey() string {
	return fmt.Sprintf("%s:%d:%d", f.Kind, f.SeasonIndex, f.Aired)
}

// FromMedia builds the chain from AniList entries plus the map's placement.
//
// Ordering is by season first, then by start date. Two entries can share a
// season - split cours - and their dates are what puts part 1 before part 2.
func FromMedia(items []anilist.Media, placement map[int]Placement) []Node {
	nodes := make([]Node, 0, len(items))

	for _, m := range items {
		if m.ID == 0 {
			continue
		}
		p := placement[m.ID]

		nodes = append(nodes, Node{
			MediaID:   m.ID,
			Title:     m.Title.Display("ru"),
			Status:    m.Status,
			Format:    m.Format,
			Episodes:  m.Episodes,
			Aired:     m.AiredCount(),
			Season:    p.Season,
			HasSeason: p.HasSeason,
			StartDate: m.StartDate.Time(),
			CoverURL:  m.Cover(),
			SiteURL:   m.SiteURL,
		})
	}

	sortNodes(nodes)
	return nodes
}

func sortNodes(nodes []Node) {
	sort.SliceStable(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]

		switch {
		case a.HasSeason && !b.HasSeason:
			return true
		case !a.HasSeason && b.HasSeason:
			return false
		case a.HasSeason && b.HasSeason && a.Season != b.Season:
			return a.Season < b.Season
		}

		if !a.StartDate.Equal(b.StartDate) {
			if a.StartDate.IsZero() {
				return false
			}
			if b.StartDate.IsZero() {
				return true
			}
			return a.StartDate.Before(b.StartDate)
		}
		return a.MediaID < b.MediaID
	})
}

// Evaluate compares the chain with what is owned and returns every finding.
//
// Owned episodes are consumed sequentially along the chain, so the result is the
// same whether Jellyfin stores proper seasons or one absolute run, and regardless
// of user-renamed season folders.
func Evaluate(chain []Node, owned int) []Finding {
	if owned < 0 {
		owned = 0
	}

	var out []Finding
	remaining := owned

	for i, n := range chain {
		total := n.Episodes
		if total <= 0 {
			// An unknown episode count still needs a denominator for coverage.
			total = n.Aired
		}

		covered := min(remaining, total)
		remaining -= covered
		covered = min(covered, max(n.Aired, 0))

		switch {
		case n.Status == anilist.StatusNotYetReleased:
			if i == 0 {
				continue // the series itself is unreleased; nothing to announce
			}
			out = append(out, Finding{
				Kind:        KindSequelAnnounced,
				MediaID:     n.MediaID,
				Title:       n.Title,
				SeasonIndex: i + 1,
				Owned:       covered,
				Total:       total,
				AirDate:     n.StartDate,
				CoverURL:    n.CoverURL,
				SiteURL:     n.SiteURL,
			})

		case n.Aired > covered:
			kind := KindEpisodesAired
			if i > 0 && covered == 0 {
				kind = KindSequelAired
				if n.Aired <= 1 {
					kind = KindSequelPremiere
				}
			}
			out = append(out, Finding{
				Kind:        kind,
				MediaID:     n.MediaID,
				Title:       n.Title,
				SeasonIndex: i + 1,
				Owned:       covered,
				Aired:       n.Aired,
				Total:       total,
				AirDate:     n.StartDate,
				CoverURL:    n.CoverURL,
				SiteURL:     n.SiteURL,
			})
		}
	}

	return out
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
