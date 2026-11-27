package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
	"github.com/gravityblast/playlog/internal/store"
)

var base = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// item builds one recently-played entry, n minutes after base.
func item(n int) map[string]any {
	return map[string]any{
		"played_at": base.Add(time.Duration(n) * time.Minute).Format("2006-01-02T15:04:05.000Z"),
		"context":   map[string]any{"type": "album", "uri": "spotify:album:al1"},
		"track": map[string]any{
			"id": fmt.Sprintf("tr%d", n%3), "name": fmt.Sprintf("Song %d", n%3), "uri": "spotify:track:x",
			"duration_ms": 200000, "explicit": false, "disc_number": 1, "track_number": n%3 + 1,
			"external_ids":  map[string]string{"isrc": "ISRC1"},
			"external_urls": map[string]string{"spotify": "https://open.spotify.com/track/x"},
			"artists":       []any{map[string]any{"id": "ar1", "name": "Karnivool"}},
			"album": map[string]any{
				"id": "al1", "name": "In Verses", "album_type": "album", "release_date": "2026-02-06",
				"release_date_precision": "day", "total_tracks": 10,
				"images": []any{
					map[string]any{"url": "small", "width": 64, "height": 64},
					map[string]any{"url": "big", "width": 640, "height": 640},
				},
				"artists": []any{map[string]any{"id": "ar1", "name": "Karnivool"}},
			},
		},
	}
}

// items returns entries for minutes from..to-1, newest first (as Spotify does).
func items(from, to int) []any {
	var out []any
	for n := to - 1; n >= from; n-- {
		out = append(out, item(n))
	}
	return out
}

type fake struct {
	srv          *httptest.Server
	page         atomic.Value // []any
	status       atomic.Int32 // next status to return once, 0 = 200
	retryAfter   string
	validToken   atomic.Value // string
	refreshCalls atomic.Int32
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	f.page.Store([]any{})
	f.validToken.Store("at1")
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/token":
			n := f.refreshCalls.Add(1)
			tok := fmt.Sprintf("at-refreshed-%d", n)
			f.validToken.Store(tok)
			fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-rotated","expires_in":3600}`, tok)
		case "/me/player/recently-played":
			if s := f.status.Swap(0); s != 0 {
				if f.retryAfter != "" {
					w.Header().Set("Retry-After", f.retryAfter)
				}
				w.WriteHeader(int(s))
				fmt.Fprint(w, `{"error":{"status":0,"message":"nope"}}`)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+f.validToken.Load().(string) {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":{"status":401,"message":"The access token expired"}}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"items": f.page.Load()})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func newSyncer(t *testing.T, f *fake) (*Syncer, *[]time.Duration) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tokenPath := filepath.Join(dir, "token.json")
	now := func() time.Time { return base.Add(2 * time.Hour) }
	if err := spotify.SaveToken(tokenPath, &spotify.Token{ClientID: "cid", AccessToken: "at1", RefreshToken: "rt1", ExpiresAt: now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	var sleeps []time.Duration
	return &Syncer{
		Client:    &spotify.Client{HTTP: f.srv.Client(), AccountsBase: f.srv.URL, APIBase: f.srv.URL, Now: now},
		Store:     st,
		TokenPath: tokenPath,
		Now:       now,
		Sleep:     func(_ context.Context, d time.Duration) error { sleeps = append(sleeps, d); return nil },
	}, &sleeps
}

func count(t *testing.T, s *Syncer, q string) int {
	t.Helper()
	var n int
	if err := s.Store.DB().QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSyncSavesAndDedupes(t *testing.T) {
	f := newFake(t)
	s, _ := newSyncer(t, f)
	ctx := context.Background()

	f.page.Store(items(0, 10))
	run, err := s.Sync(ctx)
	if err != nil || run.Fetched != 10 || run.NewPlays != 10 || run.PossibleGap {
		t.Fatalf("first: %+v err=%v", run, err)
	}
	f.page.Store(items(5, 15)) // 5 overlap, 5 new
	run, err = s.Sync(ctx)
	if err != nil || run.NewPlays != 5 || run.PossibleGap {
		t.Fatalf("second: %+v err=%v", run, err)
	}
	if n := count(t, s, "SELECT count(*) FROM plays"); n != 15 {
		t.Fatalf("plays = %d", n)
	}
	if n := count(t, s, "SELECT count(*) FROM sync_runs WHERE error IS NULL"); n != 2 {
		t.Fatalf("runs = %d", n)
	}
	var img string
	s.Store.DB().QueryRow("SELECT image_url FROM albums").Scan(&img)
	if img != "big" {
		t.Fatalf("image_url = %q, want the largest", img)
	}
}

func TestSyncFlagsPossibleGap(t *testing.T) {
	f := newFake(t)
	s, _ := newSyncer(t, f)
	ctx := context.Background()

	f.page.Store(items(0, 50))
	if run, _ := s.Sync(ctx); run.PossibleGap {
		t.Fatal("first sync into an empty database is not a gap")
	}
	f.page.Store(items(100, 150)) // 50 plays, all newer than anything saved
	run, err := s.Sync(ctx)
	if err != nil || !run.PossibleGap {
		t.Fatalf("expected gap: %+v err=%v", run, err)
	}
	f.page.Store(items(120, 170)) // overlaps: no gap
	if run, _ := s.Sync(ctx); run.PossibleGap {
		t.Fatal("overlapping window flagged as gap")
	}
}

func TestSyncRefreshesOn401(t *testing.T) {
	f := newFake(t)
	s, _ := newSyncer(t, f)
	f.validToken.Store("something-else") // stored token no longer accepted
	f.page.Store(items(0, 3))

	run, err := s.Sync(context.Background())
	if err != nil || run.NewPlays != 3 {
		t.Fatalf("%+v err=%v", run, err)
	}
	if f.refreshCalls.Load() != 1 {
		t.Fatalf("refresh calls = %d", f.refreshCalls.Load())
	}
	tok, _ := spotify.LoadToken(s.TokenPath)
	if tok.RefreshToken != "rt-rotated" || tok.AccessToken != "at-refreshed-1" {
		t.Fatalf("token not saved after refresh: %+v", tok)
	}
}

func TestSyncRefreshesExpiredTokenFirst(t *testing.T) {
	f := newFake(t)
	s, _ := newSyncer(t, f)
	tok, _ := spotify.LoadToken(s.TokenPath)
	tok.ExpiresAt = s.Now().Add(-time.Minute)
	spotify.SaveToken(s.TokenPath, tok)
	f.page.Store(items(0, 1))

	if _, err := s.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.refreshCalls.Load() != 1 {
		t.Fatalf("refresh calls = %d", f.refreshCalls.Load())
	}
}

func TestSyncWaitsOn429(t *testing.T) {
	f := newFake(t)
	s, sleeps := newSyncer(t, f)
	f.retryAfter = "7"
	f.status.Store(429)
	f.page.Store(items(0, 2))

	run, err := s.Sync(context.Background())
	if err != nil || run.NewPlays != 2 {
		t.Fatalf("%+v err=%v", run, err)
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != 7*time.Second {
		t.Fatalf("sleeps = %v", *sleeps)
	}
}

func TestSyncRecordsErrors(t *testing.T) {
	f := newFake(t)
	s, _ := newSyncer(t, f)
	f.status.Store(500)

	if _, err := s.Sync(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if n := count(t, s, "SELECT count(*) FROM sync_runs WHERE error LIKE '%HTTP 500%'"); n != 1 {
		t.Fatalf("error runs = %d", n)
	}
}

func TestConvertLocalTrack(t *testing.T) {
	plays, err := convert([]spotify.PlayHistoryJSON{{
		PlayedAt: "2026-11-27T12:00:00Z",
		Track: spotify.TrackJSON{
			Name: "Demo", URI: "spotify:local:Me:Tape:Demo:120", IsLocal: true,
			Album:   spotify.AlbumJSON{Name: "Tape"},
			Artists: []spotify.ArtistJSON{{Name: "Me"}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	tr := plays[0].Track
	if tr.ID != "spotify:local:Me:Tape:Demo:120" || tr.Album.ID != "local:Tape" || tr.Artists[0].ID != "local:Me" {
		t.Fatalf("local track ids: %+v", tr)
	}
}
