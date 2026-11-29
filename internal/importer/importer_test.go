package importer

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
	"github.com/gravityblast/playlog/internal/store"
)

func row(ts string, ms int64, id, name string) map[string]any {
	r := map[string]any{"ts": ts, "ms_played": ms, "master_metadata_track_name": name,
		"master_metadata_album_artist_name": "Karnivool", "master_metadata_album_album_name": "In Verses"}
	if id != "" {
		r["spotify_track_uri"] = "spotify:track:" + id
	}
	return r
}

var exportRows = []map[string]any{
	row("2020-01-01T10:00:00Z", 200000, "t1", "Aozora"),
	row("2020-01-01T10:00:00Z", 200000, "t1", "Aozora"),   // listed twice
	row("2020-01-01T10:00:00Z", 150000, "t2", "Gone"),     // same second, other device
	row("2020-01-01T10:05:00Z", 5000, "t1", "Aozora"),     // skipped after 5 s
	row("2020-01-01T10:06:00Z", 900000, "", "A podcast"),  // episode
	row("2026-11-27T13:20:40Z", 200000, "t3", "Lost one"), // Spotify no longer has it
	row("2026-11-27T13:30:00Z", 200000, "t1", "Aozora"),   // already saved by the live sync
}

func writeExport(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Spotify Extended Streaming History")
	os.MkdirAll(dir, 0o755)
	b, _ := json.Marshal(exportRows)
	os.WriteFile(filepath.Join(dir, "Streaming_History_Audio_2020-2026_0.json"), b, 0o644)
	os.WriteFile(filepath.Join(dir, "Streaming_History_Video_2020.json"), []byte(`[{"ts":"x"}]`), 0o644)
	return filepath.Dir(dir)
}

func fakeAPI(t *testing.T, calls *int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tracks" {
			http.NotFound(w, r)
			return
		}
		*calls++
		var out []any
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			if id == "t3" {
				out = append(out, nil)
				continue
			}
			out = append(out, map[string]any{"id": id, "name": "name-" + id, "duration_ms": 1000,
				"artists": []any{map[string]any{"id": "a1", "name": "Karnivool"}},
				"album":   map[string]any{"id": "al1", "name": "In Verses", "artists": []any{map[string]any{"id": "a1", "name": "Karnivool"}}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"tracks": out})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setup(t *testing.T, calls *int) (*Importer, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "playlog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tokenPath := filepath.Join(dir, "token.json")
	spotify.SaveToken(tokenPath, &spotify.Token{ClientID: "c", AccessToken: "at", RefreshToken: "rt", ExpiresAt: time.Now().Add(time.Hour)})
	// A play the live sync already saved, 20 s off from the export's time.
	live := store.Track{ID: "t1", Name: "Aozora", Artists: []store.Artist{{ID: "a1", Name: "Karnivool"}},
		Album: store.Album{ID: "al1", Name: "In Verses", Artists: []store.Artist{{ID: "a1", Name: "Karnivool"}}}}
	at, _ := time.Parse(time.RFC3339, "2026-11-27T13:30:20.500Z")
	if _, err := st.SavePlays(context.Background(), []store.Play{{PlayedAt: at, Track: live}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	srv := fakeAPI(t, calls)
	im := &Importer{
		Client: &spotify.Client{HTTP: srv.Client(), APIBase: srv.URL, AccountsBase: srv.URL, Now: time.Now},
		Store:  st, TokenPath: tokenPath, MinPlayed: DefaultMinPlayed, Now: time.Now,
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
	return im, st
}

func TestImport(t *testing.T) {
	calls := 0
	im, st := setup(t, &calls)
	src := writeExport(t)
	res, err := im.Import(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Files: 1, Rows: 7, Short: 1, NotSongs: 1, Duplicates: 1, AlreadySaved: 1, NewTracks: 2, NotOnSpotify: 1, NewPlays: 3}
	res.First, res.Last = time.Time{}, time.Time{}
	if res != want {
		t.Fatalf("result\n got %+v\nwant %+v", res, want)
	}
	if calls != 1 {
		t.Errorf("tracks calls = %d, want 1 (t1 is already known)", calls)
	}
	var got []string
	rows, _ := st.DB().Query("SELECT played_at || ' ' || track || ' / ' || album FROM plays_full ORDER BY played_at")
	for rows.Next() {
		var s string
		rows.Scan(&s)
		got = append(got, s)
	}
	wantRows := []string{
		"2020-01-01T10:00:00.000Z Aozora / In Verses",
		"2020-01-01T10:00:00.001Z name-t2 / In Verses",
		"2026-11-27T13:20:40.000Z Lost one / In Verses",
		"2026-11-27T13:30:20.500Z Aozora / In Verses",
	}
	if strings.Join(got, "\n") != strings.Join(wantRows, "\n") {
		t.Fatalf("plays:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantRows, "\n"))
	}
	var albumID string
	st.DB().QueryRow("SELECT album_id FROM tracks WHERE track_id = 't3'").Scan(&albumID)
	if albumID != "export:Karnivool - In Verses" {
		t.Errorf("album for a track Spotify no longer has = %q", albumID)
	}

	// Running it again changes nothing.
	res, err = im.Import(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.NewPlays != 0 || res.AlreadySaved != 4 || res.NewTracks != 0 {
		t.Fatalf("second run: %+v", res)
	}
}

func TestImportZipAndDryRun(t *testing.T) {
	calls := 0
	im, _ := setup(t, &calls)
	zipPath := filepath.Join(t.TempDir(), "my_spotify_data.zip")
	f, _ := os.Create(zipPath)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("Spotify Extended Streaming History/Streaming_History_Audio_2020.json")
	json.NewEncoder(w).Encode(exportRows)
	zw.Close()
	f.Close()

	im.DryRun = true
	res, err := im.Import(context.Background(), zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 1 || res.NewPlays != 3 || res.NewTracks != 2 || calls != 0 {
		t.Fatalf("dry run: %+v, calls %d", res, calls)
	}
}

func TestImportNoFiles(t *testing.T) {
	calls := 0
	im, _ := setup(t, &calls)
	if _, err := im.Import(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "Streaming_History_Audio") {
		t.Fatalf("err = %v", err)
	}
}
