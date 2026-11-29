// Package syncer fetches recent plays from Spotify and saves them.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
	"github.com/gravityblast/playlog/internal/store"
)

// MaxRecent is the most plays Spotify returns; if all of them are new, some may have been missed.
const MaxRecent = 50

// maxRetryWait caps how long a single sync waits on a 429 before giving up.
const maxRetryWait = 2 * time.Minute

type Syncer struct {
	Client    *spotify.Client
	Store     *store.Store
	TokenPath string
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) error
}

// Sync runs one fetch-and-save cycle and records it in sync_runs.
func (s *Syncer) Sync(ctx context.Context) (store.Run, error) {
	run := store.Run{StartedAt: s.Now()}
	err := s.sync(ctx, &run)
	run.FinishedAt = s.Now()
	run.Err = err
	if recErr := s.Store.RecordRun(context.WithoutCancel(ctx), run); recErr != nil && err == nil {
		err = recErr
	}
	return run, err
}

func (s *Syncer) sync(ctx context.Context, run *store.Run) error {
	tok, err := spotify.LoadToken(s.TokenPath)
	if err != nil {
		return err
	}
	if tok.Expired(s.Now()) {
		if err := s.refresh(ctx, tok); err != nil {
			return err
		}
	}

	items, err := s.fetch(ctx, tok)
	if err != nil {
		return err
	}
	plays, err := convert(items)
	if err != nil {
		return err
	}
	run.Fetched = len(plays)

	latest, hadAny, err := s.Store.LatestPlayedAt(ctx)
	if err != nil {
		return err
	}
	n, err := s.Store.SavePlays(ctx, plays, s.Now())
	if err != nil {
		return err
	}
	run.NewPlays = n
	// Every fetched play is newer than anything saved: plays between them may be lost.
	run.PossibleGap = hadAny && len(plays) >= MaxRecent && plays[0].PlayedAt.After(latest)
	return nil
}

// fetch calls recently-played, refreshing once on 401 and waiting once on 429.
func (s *Syncer) fetch(ctx context.Context, tok *spotify.Token) ([]spotify.PlayHistoryJSON, error) {
	refreshed, waited := false, false
	for {
		items, err := s.Client.RecentlyPlayed(ctx, tok.AccessToken)
		var apiErr *spotify.APIError
		if !errors.As(err, &apiErr) {
			return items, err
		}
		switch {
		case apiErr.Status == http.StatusUnauthorized && !refreshed:
			refreshed = true
			if err := s.refresh(ctx, tok); err != nil {
				return nil, err
			}
		case apiErr.Status == http.StatusTooManyRequests && !waited && apiErr.RetryAfter <= maxRetryWait:
			waited = true
			wait := apiErr.RetryAfter
			if wait <= 0 {
				wait = 5 * time.Second
			}
			if err := s.Sleep(ctx, wait); err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
	}
}

func (s *Syncer) refresh(ctx context.Context, tok *spotify.Token) error {
	if err := s.Client.Refresh(ctx, tok); err != nil {
		return fmt.Errorf("refreshing access token (if this keeps failing, run playlog login again): %w", err)
	}
	return spotify.SaveToken(s.TokenPath, tok)
}

// SleepContext waits for d or until ctx is done.
func SleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// convert maps API items to store plays, oldest first.
func convert(items []spotify.PlayHistoryJSON) ([]store.Play, error) {
	plays := make([]store.Play, 0, len(items))
	for _, it := range items {
		at, err := time.Parse(time.RFC3339Nano, it.PlayedAt)
		if err != nil {
			return nil, fmt.Errorf("bad played_at %q: %w", it.PlayedAt, err)
		}
		p := store.Play{PlayedAt: at, Track: ConvertTrack(it.Track)}
		if it.Context != nil {
			p.ContextType, p.ContextURI = it.Context.Type, it.Context.URI
		}
		plays = append(plays, p)
	}
	sort.Slice(plays, func(i, j int) bool { return plays[i].PlayedAt.Before(plays[j].PlayedAt) })
	return plays, nil
}

// ConvertTrack maps a Web API track to the stored form (also used by the importer).
func ConvertTrack(t spotify.TrackJSON) store.Track {
	id := t.ID
	if id == "" {
		id = t.URI // local files have no ID
	}
	a := t.Album
	albumID := a.ID
	if albumID == "" {
		albumID = "local:" + a.Name
	}
	return store.Track{
		ID: id, Name: t.Name, DurationMS: t.DurationMS, Explicit: t.Explicit, IsLocal: t.IsLocal,
		DiscNumber: t.DiscNumber, TrackNumber: t.TrackNumber, ISRC: t.ExternalIDs["isrc"],
		URL: t.ExternalURLs["spotify"], Artists: convertArtists(t.Artists),
		Album: store.Album{
			ID: albumID, Name: a.Name, Type: a.AlbumType, ReleaseDate: a.ReleaseDate,
			Precision: a.ReleaseDatePrecision, TotalTracks: a.TotalTracks, ImageURL: largestImage(a.Images),
			URL: a.ExternalURLs["spotify"], Artists: convertArtists(a.Artists),
		},
	}
}

func convertArtists(in []spotify.ArtistJSON) []store.Artist {
	out := make([]store.Artist, 0, len(in))
	seen := map[string]bool{}
	for _, a := range in {
		id := a.ID
		if id == "" {
			id = "local:" + a.Name
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, store.Artist{ID: id, Name: a.Name, URL: a.ExternalURLs["spotify"]})
	}
	return out
}

func largestImage(images []spotify.ImageJSON) string {
	best, bestW := "", -1
	for _, im := range images {
		if im.Width > bestW {
			best, bestW = im.URL, im.Width
		}
	}
	return best
}
