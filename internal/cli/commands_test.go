package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
)

func fakeAPI(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me/player/recently-played" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{
			"played_at": "2026-11-27T15:32:10.123Z",
			"track": map[string]any{
				"id": "t1", "name": "Aozora", "duration_ms": 300000,
				"artists": []any{map[string]any{"id": "a1", "name": "Karnivool"}},
				"album": map[string]any{"id": "al1", "name": "In Verses",
					"artists": []any{map[string]any{"id": "a1", "name": "Karnivool"}}},
			},
		}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func loggedInDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	err := spotify.SaveToken(filepath.Join(dir, "token.json"), &spotify.Token{
		ClientID: "cid", AccessToken: "at", RefreshToken: "rt", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSyncThenStatus(t *testing.T) {
	srv := fakeAPI(t)
	dir := loggedInDir(t)
	e, out := testEnv(t, strings.NewReader(""), nil, srv.URL, srv.Client())

	if err := e.run([]string{"sync", "--data-dir", dir}); err != nil {
		t.Fatalf("sync: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "fetched 1 plays, 1 new") {
		t.Fatalf("sync output:\n%s", out.String())
	}
	if err := e.run([]string{"status", "--data-dir", dir}); err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, want := range []string{"logged in", "Plays:          1 (1 tracks, 1 albums, 1 artists)", "Aozora — Karnivool", "ok, 1 new"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status output missing %q:\n%s", want, out.String())
		}
	}
}

func TestSyncNotLoggedIn(t *testing.T) {
	e, _ := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	err := e.run([]string{"sync", "--data-dir", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "playlog login") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunStopsWhenNotLoggedIn(t *testing.T) {
	e, _ := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	err := e.run([]string{"run", "--data-dir", t.TempDir(), "--interval", "1m"})
	if err == nil || !strings.Contains(err.Error(), "playlog login") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsShortInterval(t *testing.T) {
	e, _ := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	if err := e.run([]string{"run", "--interval", "10s"}); err == nil {
		t.Fatal("expected error for 10s interval")
	}
}

func TestNoArgsShowsHelpAndFiles(t *testing.T) {
	dir := loggedInDir(t)
	e, out := testEnv(t, strings.NewReader(""), map[string]string{"PLAYLOG_DATA_DIR": dir}, "http://unused", http.DefaultClient)
	if err := e.run(nil); err != nil {
		t.Fatalf("no args: %v", err)
	}
	for _, want := range []string{
		"Commands:",
		filepath.Join(dir, "playlog.db") + " (not created yet)",
		filepath.Join(dir, "token.json") + " (exists)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestSchemaAndUnknownCommand(t *testing.T) {
	e, out := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	if err := e.run([]string{"schema"}); err != nil || !strings.Contains(out.String(), "CREATE VIEW IF NOT EXISTS plays_full") {
		t.Fatalf("schema: %v", err)
	}
	if err := e.run([]string{"nope"}); err == nil {
		t.Fatal("unknown command should fail")
	}
}
