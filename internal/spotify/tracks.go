package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MaxTracksPerRequest is how many IDs Spotify accepts in one "Get Several Tracks" call.
const MaxTracksPerRequest = 50

// Tracks looks up full track details (album, artists, duration...) for up to 50 IDs.
// The result has one entry per ID, in the same order; an entry is nil when Spotify
// no longer knows that track.
func (c *Client) Tracks(ctx context.Context, accessToken string, ids []string) ([]*TrackJSON, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxTracksPerRequest {
		return nil, errors.New("too many track IDs in one request")
	}
	u := c.APIBase + "/tracks?ids=" + url.QueryEscape(strings.Join(ids, ","))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, decodeAPIError(resp, body)
	}
	var page struct {
		Tracks []*TrackJSON `json:"tracks"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decoding tracks: %w", err)
	}
	if len(page.Tracks) != len(ids) {
		return nil, fmt.Errorf("asked for %d tracks, Spotify returned %d", len(ids), len(page.Tracks))
	}
	return page.Tracks, nil
}
