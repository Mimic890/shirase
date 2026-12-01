// Package anilist is a small GraphQL client for the public AniList API.
//
// AniList is the source of truth for what exists and when it airs. The client
// only reads, spaces its requests, honours Retry-After and never caches - the
// store does that so a cache can be inspected and wiped independently.
package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Airing status values used by AniList.
const (
	StatusFinished       = "FINISHED"
	StatusReleasing      = "RELEASING"
	StatusNotYetReleased = "NOT_YET_RELEASED"
	StatusCancelled      = "CANCELLED"
	StatusHiatus         = "HIATUS"
)

// Relation types.
const (
	RelationSequel  = "SEQUEL"
	RelationPrequel = "PREQUEL"
)

// maxPerPage is AniList's page limit.
const maxPerPage = 50

// mediaFields is shared by every query, so the type stays consistent.
const mediaFields = `
	id
	idMal
	title { romaji english native }
	status
	format
	episodes
	seasonYear
	startDate { year month day }
	endDate { year month day }
	coverImage { large extraLarge }
	siteUrl
	genres
	isAdult
	nextAiringEpisode { episode airingAt }
	relations { edges { relationType node { id } } }
`

// Title holds the three names AniList exposes.
type Title struct {
	Romaji  string `json:"romaji"`
	English string `json:"english"`
	Native  string `json:"native"`
}

// Display picks a name for a locale. AniList has no Russian titles, so `ru`
// prefers the English name and falls back to the romaji.
func (t Title) Display(locale string) string {
	switch locale {
	case "ru":
		if t.English != "" {
			return t.English
		}
		return t.Romaji
	default:
		if t.Romaji != "" {
			return t.Romaji
		}
		return t.English
	}
}

// FuzzyDate is a date AniList may only partially know.
type FuzzyDate struct {
	Year  int `json:"year"`
	Month int `json:"month"`
	Day   int `json:"day"`
}

// Time converts the date to UTC midnight. Missing parts fall back to January 1,
// and a missing year yields the zero time.
func (d FuzzyDate) Time() time.Time {
	if d.Year == 0 {
		return time.Time{}
	}
	month, day := d.Month, d.Day
	if month < 1 || month > 12 {
		month = 1
	}
	if day < 1 || day > 31 {
		day = 1
	}
	return time.Date(d.Year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// NextAiring describes the upcoming episode of a releasing show.
type NextAiring struct {
	Episode   int   `json:"episode"`
	AiringAt  int64 `json:"airingAt"`
	TimeUntil int64 `json:"timeUntilAiring"`
}

// Cover holds the artwork urls.
type Cover struct {
	Large      string `json:"large"`
	ExtraLarge string `json:"extraLarge"`
}

// RelationEdge links two media entries.
type RelationEdge struct {
	RelationType string `json:"relationType"`
	Node         *Media `json:"node"`
}

// Media is one AniList entry. In anime a season is usually its own entry, which
// is the reason the chain model exists at all.
type Media struct {
	ID                int         `json:"id"`
	IDMal             int         `json:"idMal"`
	Title             Title       `json:"title"`
	Status            string      `json:"status"`
	Format            string      `json:"format"`
	Episodes          int         `json:"episodes"`
	SeasonYear        int         `json:"seasonYear"`
	StartDate         FuzzyDate   `json:"startDate"`
	EndDate           FuzzyDate   `json:"endDate"`
	CoverImage        Cover       `json:"coverImage"`
	SiteURL           string      `json:"siteUrl"`
	Genres            []string    `json:"genres"`
	IsAdult           bool        `json:"isAdult"`
	NextAiringEpisode *NextAiring `json:"nextAiringEpisode"`
	Relations         struct {
		Edges []RelationEdge `json:"edges"`
	} `json:"relations"`
}

// Cover returns the best artwork url available.
func (m Media) Cover() string {
	if m.CoverImage.ExtraLarge != "" {
		return m.CoverImage.ExtraLarge
	}
	return m.CoverImage.Large
}

// AiredCount is how many episodes have been released.
//
// A releasing show knows this exactly through nextAiringEpisode - the episode it
// is counting up to has not aired yet. A finished show has aired everything.
func (m Media) AiredCount() int {
	switch {
	case m.Status == StatusNotYetReleased:
		return 0
	case m.NextAiringEpisode != nil && m.NextAiringEpisode.Episode > 0:
		return m.NextAiringEpisode.Episode - 1
	case m.Episodes > 0:
		return m.Episodes
	default:
		return 0
	}
}

// Related returns the linked entries of one relation type.
func (m Media) Related(relationType string) []*Media {
	var out []*Media
	for _, edge := range m.Relations.Edges {
		if !strings.EqualFold(edge.RelationType, relationType) || edge.Node == nil {
			continue
		}
		out = append(out, edge.Node)
	}
	return out
}

// APIError is returned for GraphQL errors and non-2xx answers.
type APIError struct {
	Status   int
	Messages []string
}

func (e *APIError) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("anilist: status %d", e.Status)
	}
	return fmt.Sprintf("anilist: status %d: %s", e.Status, strings.Join(e.Messages, "; "))
}

// Client calls the GraphQL endpoint.
type Client struct {
	endpoint    string
	http        *http.Client
	minInterval time.Duration
	maxRetries  int

	mu   sync.Mutex
	last time.Time
}

// New builds a client. minInterval is the spacing between requests; AniList
// allows about 90 requests per minute.
func New(endpoint string, timeout, minInterval time.Duration) (*Client, error) {
	if endpoint == "" {
		return nil, fmt.Errorf("anilist: empty endpoint")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		endpoint:    endpoint,
		http:        &http.Client{Timeout: timeout},
		minInterval: minInterval,
		maxRetries:  3,
	}, nil
}

// MediaByID reads one entry.
func (c *Client) MediaByID(ctx context.Context, id int) (Media, error) {
	if id <= 0 {
		return Media{}, fmt.Errorf("anilist: invalid media id %d", id)
	}

	var data struct {
		Media Media `json:"Media"`
	}
	if err := c.do(ctx, `query ($id: Int) { Media(id: $id, type: ANIME) {`+mediaFields+`} }`,
		map[string]any{"id": id}, &data); err != nil {
		return Media{}, err
	}
	if data.Media.ID == 0 {
		return Media{}, fmt.Errorf("anilist: media %d not found", id)
	}
	return data.Media, nil
}

// MediaByMalID reads one entry by its MyAnimeList id. The id map sometimes
// knows a show's MAL id but not its AniList id, and this closes that gap.
func (c *Client) MediaByMalID(ctx context.Context, malID int) (Media, error) {
	if malID <= 0 {
		return Media{}, fmt.Errorf("anilist: invalid mal id %d", malID)
	}

	var data struct {
		Media Media `json:"Media"`
	}
	if err := c.do(ctx, `query ($idMal: Int) { Media(idMal: $idMal, type: ANIME) {`+mediaFields+`} }`,
		map[string]any{"idMal": malID}, &data); err != nil {
		return Media{}, err
	}
	if data.Media.ID == 0 {
		return Media{}, fmt.Errorf("anilist: mal %d not found", malID)
	}
	return data.Media, nil
}

// MediaByIDs reads many entries, in chunks of the page limit. The result follows
// the order of ids as closely as AniList allows; callers sort by their own rules
// anyway.
func (c *Client) MediaByIDs(ctx context.Context, ids []int) ([]Media, error) {
	unique := make([]int, 0, len(ids))
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}

	var out []Media
	for start := 0; start < len(unique); start += maxPerPage {
		end := min(start+maxPerPage, len(unique))
		chunk := unique[start:end]

		var data struct {
			Page struct {
				Media []Media `json:"media"`
			} `json:"Page"`
		}
		query := fmt.Sprintf(`query ($ids: [Int]) { Page(page: 1, perPage: %d) { media(id_in: $ids, type: ANIME) { %s } } }`,
			len(chunk), mediaFields)

		if err := c.do(ctx, query, map[string]any{"ids": chunk}, &data); err != nil {
			return nil, err
		}
		out = append(out, data.Page.Media...)
	}
	return out, nil
}

// Search looks up entries by name. It is the fallback path for titles the id map
// does not know, not the normal one.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Media, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("anilist: empty search query")
	}
	if limit <= 0 || limit > maxPerPage {
		limit = 10
	}

	var data struct {
		Page struct {
			Media []Media `json:"media"`
		} `json:"Page"`
	}
	q := fmt.Sprintf(`query ($search: String) { Page(page: 1, perPage: %d) { media(search: $search, type: ANIME, sort: SEARCH_MATCH) { %s } } }`,
		limit, mediaFields)

	if err := c.do(ctx, q, map[string]any{"search": query}, &data); err != nil {
		return nil, err
	}
	return data.Page.Media, nil
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
		Status  int    `json:"status"`
	} `json:"errors"`
}

// do performs one request, spacing requests and retrying rate limits.
func (c *Client) do(ctx context.Context, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(graphQLRequest{Query: query, Variables: vars})
	if err != nil {
		return fmt.Errorf("anilist: encode request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}

		payload, err := c.post(ctx, body)
		if err != nil {
			return err
		}

		apiErr := parseEnvelope(payload)

		retryAfter, retryable := classify(payload.statusCode, payload.retryAfter)
		if retryable {
			if attempt < c.maxRetries {
				lastErr = apiErr
				if err := sleep(ctx, retryAfter); err != nil {
					return err
				}
				continue
			}
			if apiErr != nil {
				return apiErr
			}
		}
		if apiErr != nil {
			return apiErr
		}

		var envelope graphQLResponse
		if err := json.Unmarshal(payload.body, &envelope); err != nil {
			return fmt.Errorf("anilist: decode response: %w", err)
		}
		if len(envelope.Data) == 0 {
			return &APIError{Status: payload.statusCode, Messages: []string{"empty response"}}
		}
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			return fmt.Errorf("anilist: decode data: %w", err)
		}
		return nil
	}
	return lastErr
}

// parseEnvelope turns a non-2xx or errored answer into a typed error.
func parseEnvelope(payload httpResult) error {
	var envelope graphQLResponse
	_ = json.Unmarshal(payload.body, &envelope)

	messages := make([]string, 0, len(envelope.Errors))
	for _, e := range envelope.Errors {
		messages = append(messages, e.Message)
	}

	if payload.statusCode < 200 || payload.statusCode > 299 {
		return &APIError{Status: payload.statusCode, Messages: messages}
	}
	if len(messages) > 0 {
		return &APIError{Status: payload.statusCode, Messages: messages}
	}
	return nil
}

type httpResult struct {
	statusCode int
	body       []byte
	retryAfter time.Duration
}

func (c *Client) post(ctx context.Context, body []byte) (httpResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return httpResult{}, fmt.Errorf("anilist: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return httpResult{}, fmt.Errorf("anilist: request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return httpResult{}, fmt.Errorf("anilist: read response: %w", err)
	}
	return httpResult{statusCode: resp.StatusCode, body: raw, retryAfter: retryDelay(resp)}, nil
}

// classify decides whether a response should be retried and after how long.
func classify(status int, retryAfter time.Duration) (time.Duration, bool) {
	switch {
	case status == http.StatusTooManyRequests:
		if retryAfter <= 0 {
			retryAfter = 2 * time.Second
		}
		return retryAfter, true
	case status >= 500:
		if retryAfter <= 0 {
			retryAfter = time.Second
		}
		return retryAfter, true
	default:
		return 0, false
	}
}

// retryDelay reads Retry-After in seconds or as an HTTP date, then falls back to
// AniList's rate-limit reset header.
func retryDelay(resp *http.Response) time.Duration {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if seconds, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && seconds >= 0 {
			return time.Duration(seconds) * time.Second
		}
		if when, err := http.ParseTime(v); err == nil {
			if d := time.Until(when); d > 0 {
				return d
			}
			return 0
		}
	}
	if v := resp.Header.Get("X-RateLimit-Reset"); v != "" {
		if unix, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			if d := time.Until(time.Unix(unix, 0)); d > 0 {
				return d
			}
		}
	}
	return 0
}

// wait enforces the minimum spacing between requests.
func (c *Client) wait(ctx context.Context) error {
	if c.minInterval <= 0 {
		return nil
	}

	c.mu.Lock()
	waitFor := time.Until(c.last.Add(c.minInterval))
	c.last = time.Now()
	c.mu.Unlock()

	if waitFor <= 0 {
		return nil
	}
	return sleep(ctx, waitFor)
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
