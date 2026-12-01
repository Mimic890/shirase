// Package jellyfin is a read-only client for the Jellyfin API.
//
// It never writes: no POST, PUT or DELETE leaves this package. Everything here
// is a GET, which is what makes it impossible for a bug in shirase to damage the
// library.
package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// pageSize is the number of items requested per page. Jellyfin caps it at 1000;
// 200 keeps responses small and pagination obvious.
const pageSize = 200

// Client talks to one Jellyfin server.
type Client struct {
	base *url.URL
	key  string
	http *http.Client
}

// New builds a client. The key only needs read access.
func New(base, apiKey string, timeout time.Duration) (*Client, error) {
	if base == "" {
		return nil, fmt.Errorf("jellyfin: empty base url")
	}
	if apiKey == "" {
		return nil, fmt.Errorf("jellyfin: empty api key")
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("jellyfin: invalid base url %q", base)
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		base: u,
		key:  apiKey,
		http: &http.Client{Timeout: timeout},
	}, nil
}

// Info is the subset of /System/Info used for logging and diagnostics.
type Info struct {
	ServerName string `json:"ServerName"`
	Version    string `json:"Version"`
	ID         string `json:"Id"`
}

// Library is a virtual folder on the server.
type Library struct {
	Name           string   `json:"Name"`
	ItemID         string   `json:"ItemId"`
	CollectionType string   `json:"CollectionType"`
	Locations      []string `json:"Locations"`
}

// IsSeriesContainer reports whether a library can hold series. Custom libraries
// have no collection type, which is where hand-curated anime libraries live.
func (l Library) IsSeriesContainer() bool {
	return l.CollectionType == "" || l.CollectionType == "tvshows"
}

// Series is one show as the library knows it.
type Series struct {
	ID          string            `json:"Id"`
	Name        string            `json:"Name"`
	Year        int               `json:"ProductionYear"`
	Genres      []string          `json:"Genres"`
	ProviderIDs map[string]string `json:"ProviderIds"`
}

// ProviderID returns one external id, or "" when absent.
func (s Series) ProviderID(name string) string {
	for k, v := range s.ProviderIDs {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// Episode is one file attached to a series.
type Episode struct {
	ID           string `json:"Id"`
	SeasonNumber int    `json:"ParentIndexNumber"`
	IndexNumber  int    `json:"IndexNumber"`
	LocationType string `json:"LocationType"`
}

// Real reports whether the episode exists on disk rather than being a virtual
// placeholder Jellyfin invented for metadata.
func (e Episode) Real() bool {
	return !strings.EqualFold(e.LocationType, "Virtual")
}

// IsSpecial reports whether the episode lives outside the normal season
// numbering; those are excluded from "what I own" counts.
func (e Episode) IsSpecial() bool { return e.SeasonNumber <= 0 }

// Info reads the server version.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var out Info
	if err := c.get(ctx, "/System/Info", nil, &out); err != nil {
		return Info{}, err
	}
	return out, nil
}

// Libraries lists the virtual folders.
func (c *Client) Libraries(ctx context.Context) ([]Library, error) {
	var out []Library
	if err := c.get(ctx, "/Library/VirtualFolders", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Series reads every series in one library, following pagination.
func (c *Client) Series(ctx context.Context, libraryID string) ([]Series, error) {
	var all []Series
	start := 0

	for {
		query := url.Values{}
		query.Set("ParentId", libraryID)
		query.Set("Recursive", "true")
		query.Set("IncludeItemTypes", "Series")
		query.Set("Fields", "ProviderIds,Genres,ProductionYear")
		query.Set("EnableImages", "false")
		query.Set("Limit", strconv.Itoa(pageSize))
		query.Set("StartIndex", strconv.Itoa(start))

		var page struct {
			Items            []Series `json:"Items"`
			TotalRecordCount int      `json:"TotalRecordCount"`
		}
		if err := c.get(ctx, "/Items", query, &page); err != nil {
			return nil, err
		}

		all = append(all, page.Items...)
		start += len(page.Items)

		if len(page.Items) == 0 || start >= page.TotalRecordCount {
			break
		}
	}
	return all, nil
}

// Episodes reads every episode of a series, following pagination.
func (c *Client) Episodes(ctx context.Context, seriesID string) ([]Episode, error) {
	var all []Episode
	start := 0

	for {
		query := url.Values{}
		query.Set("Fields", "LocationType,ParentIndexNumber")
		query.Set("EnableImages", "false")
		query.Set("Limit", strconv.Itoa(pageSize))
		query.Set("StartIndex", strconv.Itoa(start))

		var page struct {
			Items            []Episode `json:"Items"`
			TotalRecordCount int       `json:"TotalRecordCount"`
		}
		if err := c.get(ctx, "/Shows/"+url.PathEscape(seriesID)+"/Episodes", query, &page); err != nil {
			return nil, err
		}

		all = append(all, page.Items...)
		start += len(page.Items)

		if len(page.Items) == 0 || start >= page.TotalRecordCount {
			break
		}
	}
	return all, nil
}

// OwnedEpisodes counts real episodes in the normal seasons, which is the single
// number the tracker compares against what has aired.
func (c *Client) OwnedEpisodes(ctx context.Context, seriesID string) (int, error) {
	episodes, err := c.Episodes(ctx, seriesID)
	if err != nil {
		return 0, err
	}

	owned := 0
	for _, e := range episodes {
		if e.Real() && !e.IsSpecial() {
			owned++
		}
	}
	return owned, nil
}

// HTTPError is returned for any non-2xx answer, so callers can branch on the
// status without parsing strings.
type HTTPError struct {
	Status int
	URL    string
	Body   string
}

func (e *HTTPError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 200 {
		body = body[:200]
	}
	if body == "" {
		return fmt.Sprintf("jellyfin: %s returned %d", e.URL, e.Status)
	}
	return fmt.Sprintf("jellyfin: %s returned %d: %s", e.URL, e.Status, body)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + path
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("jellyfin: build request %s: %w", path, err)
	}
	req.Header.Set("Authorization", fmt.Sprintf(`MediaBrowser Token="%s"`, c.key))
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("jellyfin: get %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &HTTPError{Status: resp.StatusCode, URL: u.String(), Body: string(body)}
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("jellyfin: decode %s: %w", path, err)
	}
	return nil
}
