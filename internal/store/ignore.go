package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Kinds of things that can be ignored.
var IgnoreKinds = []string{"artist", "track", "album", "playlist"}

// IsIgnoreKind reports whether k is one of IgnoreKinds.
func IsIgnoreKind(k string) bool {
	for _, x := range IgnoreKinds {
		if x == k {
			return true
		}
	}
	return false
}

// Ignored is one rule in the ignore list.
type Ignored struct {
	Kind, ID, Name string
	AddedAt        time.Time
	HiddenPlays    int // plays this rule matches
}

// Match is something in the log that matched a name lookup.
type Match struct {
	ID, Name, Detail string
}

// FindByName looks up artists, tracks or albums in the log by name, ignoring case.
// Playlists have no stored names, so they can't be found this way.
func (s *Store) FindByName(ctx context.Context, kind, name string) ([]Match, error) {
	var q string
	switch kind {
	case "artist":
		q = `SELECT artist_id, name, '' FROM artists WHERE name = ? COLLATE NOCASE ORDER BY name`
	case "track":
		q = `SELECT track_id, name, artist_names FROM tracks WHERE name = ? COLLATE NOCASE ORDER BY artist_names`
	case "album":
		q = `SELECT album_id, name, artist_names FROM albums WHERE name = ? COLLATE NOCASE ORDER BY artist_names`
	default:
		return nil, fmt.Errorf("can't look up a %s by name", kind)
	}
	rows, err := s.db.QueryContext(ctx, q, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Match
	for rows.Next() {
		var m Match
		if err := rows.Scan(&m.ID, &m.Name, &m.Detail); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// NameOf returns the stored name of an artist, track or album, or "" if unknown.
func (s *Store) NameOf(ctx context.Context, kind, id string) (string, error) {
	var q string
	switch kind {
	case "artist":
		q = `SELECT name FROM artists WHERE artist_id = ?`
	case "track":
		q = `SELECT name || ' — ' || artist_names FROM tracks WHERE track_id = ?`
	case "album":
		q = `SELECT name || ' — ' || artist_names FROM albums WHERE album_id = ?`
	default:
		return "", nil
	}
	var name string
	err := s.db.QueryRowContext(ctx, q, id).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

// AddIgnore adds a rule, or updates its name if it already exists.
func (s *Store) AddIgnore(ctx context.Context, kind, id, name string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ignored (kind, id, name, added_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(kind, id) DO UPDATE SET name = coalesce(excluded.name, ignored.name)`,
		kind, id, nullable(name), FormatTime(now))
	return err
}

// RemoveIgnore deletes the rule matching kind and either its ID or its name
// (case-insensitive). It returns how many rules were removed.
func (s *Store) RemoveIgnore(ctx context.Context, kind, idOrName string) (int, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM ignored WHERE kind = ? AND (id = ? OR name = ? COLLATE NOCASE)`, kind, idOrName, idOrName)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ListIgnored returns all rules with how many plays each one hides.
func (s *Store) ListIgnored(ctx context.Context) ([]Ignored, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.kind, i.id, coalesce(i.name, ''), i.added_at,
		  (SELECT count(*) FROM plays_full f WHERE
		       (i.kind = 'track' AND i.id = f.track_id)
		    OR (i.kind = 'album' AND i.id = f.album_id)
		    OR (i.kind = 'playlist' AND f.context_uri = 'spotify:playlist:' || i.id)
		    OR (i.kind = 'artist' AND (
		          i.id IN (SELECT artist_id FROM track_artists WHERE track_id = f.track_id)
		       OR i.id IN (SELECT artist_id FROM album_artists WHERE album_id = f.album_id))))
		FROM ignored i ORDER BY i.kind, i.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ignored
	for rows.Next() {
		var ig Ignored
		var added string
		if err := rows.Scan(&ig.Kind, &ig.ID, &ig.Name, &added, &ig.HiddenPlays); err != nil {
			return nil, err
		}
		ig.AddedAt, _ = time.Parse(TimeFormat, added)
		out = append(out, ig)
	}
	return out, rows.Err()
}
