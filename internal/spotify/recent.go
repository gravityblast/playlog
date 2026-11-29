package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// APIError is a non-200 answer from the Web API.
type APIError struct {
	Status     int
	Message    string
	RetryAfter time.Duration // set on 429
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("Spotify API: HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("Spotify API: HTTP %d", e.Status)
}

type ArtistJSON struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	URI          string            `json:"uri"`
	ExternalURLs map[string]string `json:"external_urls"`
}

type ImageJSON struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type AlbumJSON struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	AlbumType            string            `json:"album_type"`
	ReleaseDate          string            `json:"release_date"`
	ReleaseDatePrecision string            `json:"release_date_precision"`
	TotalTracks          int               `json:"total_tracks"`
	Images               []ImageJSON       `json:"images"`
	Artists              []ArtistJSON      `json:"artists"`
	ExternalURLs         map[string]string `json:"external_urls"`
}

type TrackJSON struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	URI          string            `json:"uri"`
	DurationMS   int               `json:"duration_ms"`
	Explicit     bool              `json:"explicit"`
	IsLocal      bool              `json:"is_local"`
	DiscNumber   int               `json:"disc_number"`
	TrackNumber  int               `json:"track_number"`
	ExternalIDs  map[string]string `json:"external_ids"`
	ExternalURLs map[string]string `json:"external_urls"`
	Album        AlbumJSON         `json:"album"`
	Artists      []ArtistJSON      `json:"artists"`
}

type PlayHistoryJSON struct {
	Track    TrackJSON `json:"track"`
	PlayedAt string    `json:"played_at"`
	Context  *struct {
		Type string `json:"type"`
		URI  string `json:"uri"`
	} `json:"context"`
}

// RecentlyPlayed returns up to the last 50 plays, newest first.
func (c *Client) RecentlyPlayed(ctx context.Context, accessToken string) ([]PlayHistoryJSON, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.APIBase+"/me/player/recently-played?limit=50", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, decodeAPIError(resp, body)
	}
	var page struct {
		Items []PlayHistoryJSON `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decoding recently played: %w", err)
	}
	return page.Items, nil
}

// decodeAPIError builds an APIError from a non-200 response.
func decodeAPIError(resp *http.Response, body []byte) *APIError {
	apiErr := &APIError{Status: resp.StatusCode}
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		apiErr.Message = e.Error.Message
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
		apiErr.RetryAfter = time.Duration(s) * time.Second
	}
	return apiErr
}
