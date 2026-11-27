// Package store keeps plays in a SQLite database.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var Schema string

const schemaVersion = 2

// TimeFormat is how every timestamp is stored: UTC with milliseconds, so text
// order is time order.
const TimeFormat = "2006-01-02T15:04:05.000Z"

// FormatTime converts t to the stored text form.
func FormatTime(t time.Time) string { return t.UTC().Format(TimeFormat) }

type Artist struct {
	ID, Name, URL string
}

type Album struct {
	ID, Name, Type         string
	ReleaseDate, Precision string
	TotalTracks            int
	ImageURL, URL          string
	Artists                []Artist
}

type Track struct {
	ID, Name                string
	DurationMS              int
	Explicit, IsLocal       bool
	DiscNumber, TrackNumber int
	ISRC, URL               string
	Album                   Album
	Artists                 []Artist
}

type Play struct {
	PlayedAt                time.Time
	Track                   Track
	ContextType, ContextURI string
}

// Run describes one sync, successful or not.
type Run struct {
	StartedAt, FinishedAt time.Time
	Fetched, NewPlays     int
	PossibleGap           bool
	Err                   error
}

type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and applies the schema.
func Open(path string) (*Store, error) {
	// Create the file first so it is readable only by the current user;
	// SQLite gives the -wal and -shm files the same permissions.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	return s, nil
}

// dsn builds a SQLite URI for path, escaping characters like spaces, '#' and '?'.
func dsn(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows: C:/x -> /C:/x
	}
	u := url.URL{
		Scheme:   "file",
		Path:     p,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
	}
	return u.String()
}

func (s *Store) Close() error { return s.db.Close() }

// DB exposes the connection for read-only queries (status, tests).
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > schemaVersion {
		return fmt.Errorf("database schema version %d is newer than this playlog (%d); upgrade playlog", v, schemaVersion)
	}
	if _, err := s.db.Exec(Schema); err != nil {
		return err
	}
	_, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
	return err
}

// LatestPlayedAt returns the most recent saved play, or ok=false if there are none.
func (s *Store) LatestPlayedAt(ctx context.Context) (t time.Time, ok bool, err error) {
	var v sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT max(played_at) FROM plays").Scan(&v); err != nil {
		return time.Time{}, false, err
	}
	if !v.Valid {
		return time.Time{}, false, nil
	}
	t, err = time.Parse(TimeFormat, v.String)
	return t, err == nil, err
}

// SavePlays stores plays with their tracks, albums and artists, in one
// transaction. Plays already saved are skipped. It returns how many were new.
func (s *Store) SavePlays(ctx context.Context, plays []Play, now time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	logged := FormatTime(now)
	inserted := 0
	for _, p := range plays {
		if err := upsertTrack(ctx, tx, p.Track); err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO plays (played_at, track_id, context_type, context_uri, logged_at)
			 VALUES (?, ?, ?, ?, ?) ON CONFLICT(played_at) DO NOTHING`,
			FormatTime(p.PlayedAt), p.Track.ID, nullable(p.ContextType), nullable(p.ContextURI), logged)
		if err != nil {
			return 0, fmt.Errorf("saving play %s: %w", FormatTime(p.PlayedAt), err)
		}
		n, _ := res.RowsAffected()
		inserted += int(n)
	}
	return inserted, tx.Commit()
}

func upsertTrack(ctx context.Context, tx *sql.Tx, t Track) error {
	if t.ID == "" || t.Album.ID == "" {
		return errors.New("track or album without ID")
	}
	if err := upsertArtists(ctx, tx, t.Album.Artists); err != nil {
		return err
	}
	if err := upsertArtists(ctx, tx, t.Artists); err != nil {
		return err
	}
	a := t.Album
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO albums (album_id, name, artist_names, album_type, release_date, release_date_precision, total_tracks, image_url, spotify_url)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(album_id) DO UPDATE SET name=excluded.name, artist_names=excluded.artist_names, album_type=excluded.album_type,
		   release_date=excluded.release_date, release_date_precision=excluded.release_date_precision,
		   total_tracks=excluded.total_tracks, image_url=coalesce(excluded.image_url, albums.image_url),
		   spotify_url=coalesce(excluded.spotify_url, albums.spotify_url)`,
		a.ID, a.Name, joinNames(a.Artists), nullable(a.Type), nullable(a.ReleaseDate), nullable(a.Precision), nullableInt(a.TotalTracks),
		nullable(a.ImageURL), nullable(a.URL)); err != nil {
		return fmt.Errorf("saving album %s: %w", a.ID, err)
	}
	for i, ar := range a.Artists {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO album_artists (album_id, artist_id, position) VALUES (?, ?, ?)
			 ON CONFLICT DO UPDATE SET position=excluded.position`, a.ID, ar.ID, i); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tracks (track_id, name, artist_names, album_id, duration_ms, explicit, disc_number, track_number, isrc, is_local, spotify_url)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(track_id) DO UPDATE SET name=excluded.name, artist_names=excluded.artist_names, album_id=excluded.album_id,
		   duration_ms=excluded.duration_ms, explicit=excluded.explicit, disc_number=excluded.disc_number,
		   track_number=excluded.track_number, isrc=coalesce(excluded.isrc, tracks.isrc),
		   is_local=excluded.is_local, spotify_url=coalesce(excluded.spotify_url, tracks.spotify_url)`,
		t.ID, t.Name, joinNames(t.Artists), a.ID, nullableInt(t.DurationMS), boolInt(t.Explicit), nullableInt(t.DiscNumber),
		nullableInt(t.TrackNumber), nullable(t.ISRC), boolInt(t.IsLocal), nullable(t.URL)); err != nil {
		return fmt.Errorf("saving track %s: %w", t.ID, err)
	}
	for i, ar := range t.Artists {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO track_artists (track_id, artist_id, position) VALUES (?, ?, ?)
			 ON CONFLICT DO UPDATE SET position=excluded.position`, t.ID, ar.ID, i); err != nil {
			return err
		}
	}
	return nil
}

func upsertArtists(ctx context.Context, tx *sql.Tx, artists []Artist) error {
	for _, ar := range artists {
		if ar.ID == "" {
			return errors.New("artist without ID")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO artists (artist_id, name, spotify_url) VALUES (?, ?, ?)
			 ON CONFLICT(artist_id) DO UPDATE SET name=excluded.name,
			   spotify_url=coalesce(excluded.spotify_url, artists.spotify_url)`,
			ar.ID, ar.Name, nullable(ar.URL)); err != nil {
			return fmt.Errorf("saving artist %s: %w", ar.ID, err)
		}
	}
	return nil
}

// RecordRun saves the outcome of a sync.
func (s *Store) RecordRun(ctx context.Context, r Run) error {
	var errText any
	if r.Err != nil {
		errText = r.Err.Error()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sync_runs (started_at, finished_at, fetched, new_plays, possible_gap, error) VALUES (?, ?, ?, ?, ?, ?)`,
		FormatTime(r.StartedAt), FormatTime(r.FinishedAt), r.Fetched, r.NewPlays, boolInt(r.PossibleGap), errText)
	return err
}

func joinNames(artists []Artist) string {
	names := make([]string, len(artists))
	for i, a := range artists {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
