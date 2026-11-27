package store

import (
	"context"
	"testing"
	"time"
)

func countMyPlays(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM my_plays").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMyPlaysHonoursIgnoreRules(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	own := samplePlay(t0, "tr1") // Polyphia feat. Jason Richardson, from album al1
	kids := samplePlay(t0.Add(time.Minute), "kid1")
	kids.Track.Name = "Kids song"
	kids.Track.Artists = []Artist{{ID: "pep", Name: "Peppa Pig"}}
	kids.Track.Album = Album{ID: "kalb", Name: "Kids Album", Artists: []Artist{{ID: "pep", Name: "Peppa Pig"}}}
	fromPlaylist := samplePlay(t0.Add(2*time.Minute), "tr2")
	fromPlaylist.ContextType, fromPlaylist.ContextURI = "playlist", "spotify:playlist:PL1"
	if _, err := s.SavePlays(ctx, []Play{own, kids, fromPlaylist}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countMyPlays(t, s); n != 3 {
		t.Fatalf("no rules: my_plays = %d, want 3", n)
	}

	s.AddIgnore(ctx, "artist", "pep", "Peppa Pig", time.Now())
	if n := countMyPlays(t, s); n != 2 {
		t.Fatalf("artist rule: my_plays = %d, want 2", n)
	}
	s.AddIgnore(ctx, "playlist", "PL1", "", time.Now())
	if n := countMyPlays(t, s); n != 1 {
		t.Fatalf("playlist rule: my_plays = %d, want 1", n)
	}
	// A featured artist counts too.
	s.AddIgnore(ctx, "artist", "ar2", "Jason Richardson", time.Now())
	if n := countMyPlays(t, s); n != 0 {
		t.Fatalf("featured artist rule: my_plays = %d, want 0", n)
	}

	list, err := s.ListIgnored(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	hidden := map[string]int{}
	for _, ig := range list {
		hidden[ig.ID] = ig.HiddenPlays
	}
	if hidden["pep"] != 1 || hidden["PL1"] != 1 || hidden["ar2"] != 2 {
		t.Fatalf("hidden counts %v", hidden)
	}

	if n, _ := s.RemoveIgnore(ctx, "artist", "jason richardson"); n != 1 {
		t.Fatalf("remove by name removed %d", n)
	}
	if n, _ := s.RemoveIgnore(ctx, "playlist", "PL1"); n != 1 {
		t.Fatalf("remove by id removed %d", n)
	}
	if n := countMyPlays(t, s); n != 2 {
		t.Fatalf("after removals: my_plays = %d, want 2", n)
	}
	var total int
	s.db.QueryRow("SELECT count(*) FROM plays").Scan(&total)
	if total != 3 {
		t.Fatalf("plays must never be deleted, got %d", total)
	}
}

func TestFindByName(t *testing.T) {
	s := openTemp(t)
	s.SavePlays(context.Background(), []Play{samplePlay(time.Now(), "tr1")}, time.Now())
	m, err := s.FindByName(context.Background(), "artist", "polyphia")
	if err != nil || len(m) != 1 || m[0].ID != "ar1" {
		t.Fatalf("got %+v err=%v", m, err)
	}
	m, _ = s.FindByName(context.Background(), "album", "NEW LEVELS NEW DEVILS")
	if len(m) != 1 || m[0].Detail != "Polyphia" {
		t.Fatalf("album lookup %+v", m)
	}
}
