package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func samplePlay(at time.Time, trackID string) Play {
	pol := Artist{ID: "ar1", Name: "Polyphia", URL: "https://open.spotify.com/artist/ar1"}
	jr := Artist{ID: "ar2", Name: "Jason Richardson"}
	return Play{
		PlayedAt: at,
		Track: Track{
			ID: trackID, Name: "Nasty", DurationMS: 215000, Explicit: true, DiscNumber: 1, TrackNumber: 4,
			ISRC: "USX1", URL: "https://open.spotify.com/track/" + trackID,
			Artists: []Artist{pol, jr},
			Album: Album{ID: "al1", Name: "New Levels New Devils", Type: "album", ReleaseDate: "2018-10-12",
				Precision: "day", TotalTracks: 10, ImageURL: "https://i.scdn.co/image/x", Artists: []Artist{pol}},
		},
		ContextType: "album", ContextURI: "spotify:album:al1",
	}
}

func TestSavePlaysIsIdempotent(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 26, 15, 59, 1, 500_000_000, time.UTC)
	plays := []Play{samplePlay(t0, "tr1"), samplePlay(t0.Add(4*time.Minute), "tr1")}

	n, err := s.SavePlays(ctx, plays, time.Now())
	if err != nil || n != 2 {
		t.Fatalf("first save: n=%d err=%v", n, err)
	}
	n, err = s.SavePlays(ctx, append(plays, samplePlay(t0.Add(8*time.Minute), "tr2")), time.Now())
	if err != nil || n != 1 {
		t.Fatalf("second save: n=%d err=%v, want 1 new", n, err)
	}

	var plays_, tracks, albums, artists int
	s.db.QueryRow("SELECT count(*) FROM plays").Scan(&plays_)
	s.db.QueryRow("SELECT count(*) FROM tracks").Scan(&tracks)
	s.db.QueryRow("SELECT count(*) FROM albums").Scan(&albums)
	s.db.QueryRow("SELECT count(*) FROM artists").Scan(&artists)
	if plays_ != 3 || tracks != 2 || albums != 1 || artists != 2 {
		t.Fatalf("counts plays=%d tracks=%d albums=%d artists=%d", plays_, tracks, albums, artists)
	}
}

func TestPlaysFullView(t *testing.T) {
	s := openTemp(t)
	t0 := time.Date(2026, 11, 26, 15, 59, 1, 0, time.UTC)
	if _, err := s.SavePlays(context.Background(), []Play{samplePlay(t0, "tr1")}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var playedAt, track, artists, album, albumArtists string
	err := s.db.QueryRow("SELECT played_at, track, artists, album, album_artists FROM plays_full").
		Scan(&playedAt, &track, &artists, &album, &albumArtists)
	if err != nil {
		t.Fatal(err)
	}
	if playedAt != "2026-11-26T15:59:01.000Z" || track != "Nasty" || artists != "Polyphia, Jason Richardson" ||
		album != "New Levels New Devils" || albumArtists != "Polyphia" {
		t.Fatalf("got %q %q %q %q %q", playedAt, track, artists, album, albumArtists)
	}
}

func TestLatestPlayedAt(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	if _, ok, err := s.LatestPlayedAt(ctx); ok || err != nil {
		t.Fatalf("empty db: ok=%v err=%v", ok, err)
	}
	t0 := time.Date(2026, 11, 26, 15, 59, 1, 123_000_000, time.UTC)
	s.SavePlays(ctx, []Play{samplePlay(t0, "a"), samplePlay(t0.Add(time.Hour), "b")}, time.Now())
	got, ok, err := s.LatestPlayedAt(ctx)
	if err != nil || !ok || !got.Equal(t0.Add(time.Hour)) {
		t.Fatalf("got %v ok=%v err=%v", got, ok, err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SavePlays(context.Background(), []Play{samplePlay(time.Now(), "a")}, time.Now())
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	s.db.QueryRow("SELECT count(*) FROM plays").Scan(&n)
	if n != 1 {
		t.Fatalf("plays after reopen = %d", n)
	}
}

func TestOpenPathWithSpecialCharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Application Support #1?x")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "playlog.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not created at %s: %v", path, err)
	}
}

func TestNewDatabaseIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SavePlays(context.Background(), []Play{samplePlay(time.Now(), "a")}, time.Now())
	s.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		st, err := os.Stat(p)
		if err != nil {
			continue // -wal/-shm may be removed on close
		}
		if perm := st.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s mode %o, want 600", filepath.Base(p), perm)
		}
	}
}

func TestRecordRun(t *testing.T) {
	s := openTemp(t)
	now := time.Now()
	if err := s.RecordRun(context.Background(), Run{StartedAt: now, FinishedAt: now, Fetched: 50, NewPlays: 50, PossibleGap: true}); err != nil {
		t.Fatal(err)
	}
	var gap int
	var errText *string
	s.db.QueryRow("SELECT possible_gap, error FROM sync_runs").Scan(&gap, &errText)
	if gap != 1 || errText != nil {
		t.Fatalf("gap=%d err=%v", gap, errText)
	}
}
