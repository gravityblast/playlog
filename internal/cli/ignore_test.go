package cli

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gravityblast/playlog/internal/store"
)

func TestParseSpotifyRef(t *testing.T) {
	const id = "37i9dQZF1DXcBWIGoYBM5M"
	tests := []struct {
		kind, ref, wantID string
		wantRef, wantErr  bool
	}{
		{"playlist", "https://open.spotify.com/playlist/" + id + "?si=abc", id, true, false},
		{"playlist", "https://open.spotify.com/intl-it/playlist/" + id, id, true, false},
		{"playlist", "spotify:playlist:" + id, id, true, false},
		{"playlist", "spotify:user:someone:playlist:" + id, id, true, false},
		{"artist", id, id, true, false},
		{"artist", "Peppa Pig", "", false, false},
		{"artist", "https://open.spotify.com/album/" + id, "", true, true},
		{"artist", "https://example.com/artist/" + id, "", true, true},
		{"album", "spotify:album:short", "", true, true},
	}
	for _, tt := range tests {
		id, isRef, err := parseSpotifyRef(tt.kind, tt.ref)
		if id != tt.wantID || isRef != tt.wantRef || (err != nil) != tt.wantErr {
			t.Errorf("parseSpotifyRef(%q, %q) = %q, %v, %v", tt.kind, tt.ref, id, isRef, err)
		}
	}
}

func TestIgnoreCommands(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "playlog.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := store.Artist{ID: "pep", Name: "Peppa Pig"}
	st.SavePlays(context.Background(), []store.Play{{
		PlayedAt: time.Now(), ContextType: "playlist", ContextURI: "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M",
		Track: store.Track{ID: "t1", Name: "Bing Bong", Artists: []store.Artist{a},
			Album: store.Album{ID: "al1", Name: "My First Album", Artists: []store.Artist{a}}},
	}}, time.Now())
	st.Close()

	e, out := testEnv(t, strings.NewReader(""), map[string]string{"PLAYLOG_DATA_DIR": dir}, "http://unused", http.DefaultClient)
	mustRun := func(args ...string) {
		t.Helper()
		if err := e.run(args); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
	}

	mustRun("ignore", "artist", "peppa pig")
	mustRun("ignore", "playlist", "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", "--name", "Kids car")
	mustRun("ignored")
	for _, want := range []string{"Ignoring artist Peppa Pig", "Ignoring playlist Kids car", "hides 1 plays"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}

	if err := e.run([]string{"ignore", "artist", "Nobody"}); err == nil || !strings.Contains(err.Error(), "no artist named") {
		t.Errorf("unknown name: %v", err)
	}
	if err := e.run([]string{"ignore", "playlist", "Kids car"}); err == nil || !strings.Contains(err.Error(), "Spotify link") {
		t.Errorf("playlist by name: %v", err)
	}
	if err := e.run([]string{"ignore", "song", "x"}); err == nil {
		t.Error("bad kind should fail")
	}

	mustRun("unignore", "playlist", "kids car")
	mustRun("unignore", "artist", "pep")
	if err := e.run([]string{"unignore", "artist", "pep"}); err == nil {
		t.Error("removing a missing rule should fail")
	}
}
