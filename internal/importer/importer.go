// Package importer loads a Spotify "Extended streaming history" export into the database.
//
// The export (requested from Spotify's privacy settings) has one JSON row per play since
// the account was created, but only names and the track ID. The importer keeps plays of
// at least MinPlayed (30 s by default, the same plays the live sync sees), looks up each
// new track's album, artists and IDs with the Web API, and saves everything like a sync.
package importer

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
	"github.com/gravityblast/playlog/internal/store"
	"github.com/gravityblast/playlog/internal/syncer"
)

// DefaultMinPlayed is the shortest play imported; Spotify counts a stream after 30 seconds.
const DefaultMinPlayed = 30 * time.Second

// NearWindow: an exported play within this long of an already-saved play of the same
// track is the same play (the live sync and the export report slightly different times).
const NearWindow = 90 * time.Second

// batchPlays is how many plays are saved per transaction.
const batchPlays = 2000

// historyFile matches the audio history files in the export (not the video ones).
var historyFile = regexp.MustCompile(`(^|/)Streaming_History_Audio_[^/]*\.json$`)

// Row is one play in the export. Only the fields playlog uses are listed.
type Row struct {
	TS        string `json:"ts"`
	MSPlayed  int64  `json:"ms_played"`
	TrackURI  string `json:"spotify_track_uri"`
	TrackName string `json:"master_metadata_track_name"`
	Artist    string `json:"master_metadata_album_artist_name"`
	Album     string `json:"master_metadata_album_album_name"`
}

// Result summarizes an import.
type Result struct {
	Files        int // history files read
	Rows         int // plays in the export (songs, episodes, everything)
	Short        int // songs played for less than MinPlayed (skipped)
	NotSongs     int // podcast episodes, audiobooks, rows without a track (skipped)
	Duplicates   int // the same play listed twice in the export (skipped)
	AlreadySaved int // already in the database, from the live sync or an earlier import
	NewTracks    int // tracks looked up on Spotify
	NotOnSpotify int // of those, tracks Spotify no longer has (saved from the export's names)
	NewPlays     int
	First, Last  time.Time // range of the imported plays
}

type Importer struct {
	Client    *spotify.Client
	Store     *store.Store
	TokenPath string
	MinPlayed time.Duration
	DryRun    bool // read and count, but don't call Spotify or write anything
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) error
	Progress  func(format string, args ...any) // optional
}

type play struct {
	at  time.Time
	id  string // Spotify track ID
	row Row
}

// Import reads the export at src (the unzipped folder or the zip file) and saves its plays.
func (im *Importer) Import(ctx context.Context, src string) (Result, error) {
	var res Result
	rows, files, err := ReadExport(src)
	if err != nil {
		return res, err
	}
	if files == 0 {
		return res, fmt.Errorf("no Streaming_History_Audio_*.json files found in %s", src)
	}
	res.Files, res.Rows = files, len(rows)

	plays := im.selectPlays(rows, &res)

	saved, err := im.Store.PlayTimes(ctx)
	if err != nil {
		return res, err
	}
	fresh := plays[:0]
	for _, p := range plays {
		if near(saved[p.id], p.at) {
			res.AlreadySaved++
			continue
		}
		fresh = append(fresh, p)
	}
	plays = fresh
	if len(plays) > 0 {
		res.First, res.Last = plays[0].at, plays[len(plays)-1].at
	}

	known, err := im.Store.TrackIDs(ctx)
	if err != nil {
		return res, err
	}
	var missing []string
	example := map[string]Row{}
	for _, p := range plays {
		if !known[p.id] {
			if _, ok := example[p.id]; !ok {
				missing = append(missing, p.id)
			}
			example[p.id] = p.row
		}
	}
	res.NewTracks = len(missing)
	if im.DryRun {
		res.NewPlays = len(plays)
		return res, nil
	}

	tracks, err := im.lookup(ctx, missing, example, &res)
	if err != nil {
		return res, err
	}

	// Save in batches; each batch carries the new tracks its plays need.
	now := im.Now()
	pending := map[string]store.Track{}
	for _, t := range tracks {
		pending[t.ID] = t
	}
	for i := 0; i < len(plays); i += batchPlays {
		end := min(i+batchPlays, len(plays))
		var bt []store.Track
		refs := make([]store.PlayRef, 0, end-i)
		for _, p := range plays[i:end] {
			if t, ok := pending[p.id]; ok {
				bt = append(bt, t)
				delete(pending, p.id)
			}
			refs = append(refs, store.PlayRef{PlayedAt: p.at, TrackID: p.id})
		}
		n, err := im.Store.SaveImport(ctx, bt, refs, now)
		if err != nil {
			return res, err
		}
		res.NewPlays += n
		res.AlreadySaved += len(refs) - n
		im.progress("saved %d/%d plays", end, len(plays))
	}
	return res, nil
}

// selectPlays keeps songs played long enough, drops exact duplicates, and gives plays
// that end in the same second (on two devices) distinct times, 1 ms apart, since the
// play's end time is the key in the database. Sorted oldest first.
func (im *Importer) selectPlays(rows []Row, res *Result) []play {
	minMS := im.MinPlayed.Milliseconds()
	var out []play
	for _, r := range rows {
		id, ok := strings.CutPrefix(r.TrackURI, "spotify:track:")
		if !ok || id == "" {
			res.NotSongs++
			continue
		}
		if r.MSPlayed < minMS {
			res.Short++
			continue
		}
		at, err := time.Parse(time.RFC3339, r.TS)
		if err != nil {
			res.NotSongs++
			continue
		}
		out = append(out, play{at: at.UTC(), id: id, row: r})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].at.Equal(out[j].at) {
			return out[i].at.Before(out[j].at)
		}
		return out[i].id < out[j].id
	})
	dedup := out[:0]
	for _, p := range out {
		if n := len(dedup); n > 0 {
			last := dedup[n-1]
			if last.id == p.id && last.at.Truncate(time.Second).Equal(p.at) {
				res.Duplicates++
				continue
			}
			if !p.at.After(last.at) {
				p.at = last.at.Add(time.Millisecond)
			}
		}
		dedup = append(dedup, p)
	}
	return dedup
}

func near(times []time.Time, t time.Time) bool {
	for _, s := range times {
		if d := s.Sub(t); d < NearWindow && d > -NearWindow {
			return true
		}
	}
	return false
}

// lookup fetches track details in batches of 50. Tracks Spotify no longer has are
// built from the export's names, with "export:" IDs for their album and artist.
func (im *Importer) lookup(ctx context.Context, ids []string, example map[string]Row, res *Result) ([]store.Track, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tok, err := spotify.LoadToken(im.TokenPath)
	if err != nil {
		return nil, err
	}
	out := make([]store.Track, 0, len(ids))
	for i := 0; i < len(ids); i += spotify.MaxTracksPerRequest {
		batch := ids[i:min(i+spotify.MaxTracksPerRequest, len(ids))]
		got, err := im.fetch(ctx, tok, batch)
		if err != nil {
			return nil, err
		}
		for j, t := range got {
			if t == nil || t.Album.ID == "" {
				res.NotOnSpotify++
				out = append(out, fromExport(batch[j], example[batch[j]]))
				continue
			}
			st := syncer.ConvertTrack(*t)
			st.ID = batch[j] // keep the ID the plays use, even if Spotify relinked the track
			out = append(out, st)
		}
		if n := i + len(batch); n%1000 == 0 || n == len(ids) {
			im.progress("looked up %d/%d tracks on Spotify", n, len(ids))
		}
	}
	return out, nil
}

// fetch calls Tracks, refreshing the token on 401 and waiting on 429 or server errors.
func (im *Importer) fetch(ctx context.Context, tok *spotify.Token, ids []string) ([]*spotify.TrackJSON, error) {
	refreshed, failures := false, 0
	for {
		if tok.Expired(im.Now()) {
			if err := im.refresh(ctx, tok); err != nil {
				return nil, err
			}
		}
		got, err := im.Client.Tracks(ctx, tok.AccessToken, ids)
		if err == nil {
			return got, nil
		}
		var apiErr *spotify.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized && !refreshed:
			refreshed = true
			if err := im.refresh(ctx, tok); err != nil {
				return nil, err
			}
			continue
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
			wait := apiErr.RetryAfter
			if wait <= 0 {
				wait = 5 * time.Second
			}
			im.progress("Spotify asked to slow down; waiting %s", wait)
			if err := im.Sleep(ctx, wait+time.Second); err != nil {
				return nil, err
			}
			continue
		}
		// Server errors and network hiccups: retry a few times.
		failures++
		if failures > 4 || ctx.Err() != nil || (errors.As(err, &apiErr) && apiErr.Status < 500) {
			return nil, err
		}
		if err := im.Sleep(ctx, time.Duration(failures)*3*time.Second); err != nil {
			return nil, err
		}
	}
}

func (im *Importer) refresh(ctx context.Context, tok *spotify.Token) error {
	if err := im.Client.Refresh(ctx, tok); err != nil {
		return fmt.Errorf("refreshing access token (if this keeps failing, run playlog login again): %w", err)
	}
	return spotify.SaveToken(im.TokenPath, tok)
}

func fromExport(id string, r Row) store.Track {
	artist := store.Artist{ID: "export:" + r.Artist, Name: r.Artist}
	album := r.Album
	if album == "" {
		album = r.TrackName
	}
	return store.Track{
		ID: id, Name: r.TrackName, URL: "https://open.spotify.com/track/" + id,
		Artists: []store.Artist{artist},
		Album:   store.Album{ID: "export:" + r.Artist + " - " + album, Name: album, Artists: []store.Artist{artist}},
	}
}

func (im *Importer) progress(format string, args ...any) {
	if im.Progress != nil {
		im.Progress(format, args...)
	}
}

// ReadExport reads every audio history file in a folder (searched recursively) or zip.
func ReadExport(src string) (rows []Row, files int, err error) {
	info, err := os.Stat(src)
	if err != nil {
		return nil, 0, err
	}
	add := func(name string, r io.Reader) error {
		var part []Row
		if err := json.NewDecoder(r).Decode(&part); err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		rows = append(rows, part...)
		files++
		return nil
	}
	if info.IsDir() {
		err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !historyFile.MatchString(filepath.ToSlash(p)) {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			return add(p, f)
		})
		return rows, files, err
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, 0, fmt.Errorf("%s is neither a folder nor a zip file: %w", src, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !historyFile.MatchString(path.Clean(f.Name)) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, 0, err
		}
		err = add(f.Name, rc)
		rc.Close()
		if err != nil {
			return nil, 0, err
		}
	}
	return rows, files, nil
}
