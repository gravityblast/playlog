package store

import (
	"context"
	"fmt"
	"time"
)

// PlayRef is a play of a track that is already (or about to be) saved in tracks.
type PlayRef struct {
	PlayedAt time.Time
	TrackID  string
}

// TrackIDs returns the IDs of every saved track.
func (s *Store) TrackIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT track_id FROM tracks")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// PlayTimes returns when each track was played, for every saved play.
func (s *Store) PlayTimes(ctx context.Context) (map[string][]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT track_id, played_at FROM plays")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]time.Time{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		t, err := time.Parse(TimeFormat, at)
		if err != nil {
			return nil, fmt.Errorf("bad played_at %q: %w", at, err)
		}
		out[id] = append(out[id], t)
	}
	return out, rows.Err()
}

// SaveImport saves new tracks (with their albums and artists) and then plays that
// refer to tracks by ID, in one transaction. Plays already saved are skipped.
// It returns how many plays were new.
func (s *Store) SaveImport(ctx context.Context, tracks []Track, plays []PlayRef, now time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, t := range tracks {
		if err := upsertTrack(ctx, tx, t); err != nil {
			return 0, err
		}
	}
	logged := FormatTime(now)
	inserted := 0
	for _, p := range plays {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO plays (played_at, track_id, context_type, context_uri, logged_at)
			 VALUES (?, ?, NULL, NULL, ?) ON CONFLICT(played_at) DO NOTHING`,
			FormatTime(p.PlayedAt), p.TrackID, logged)
		if err != nil {
			return 0, fmt.Errorf("saving play %s: %w", FormatTime(p.PlayedAt), err)
		}
		n, _ := res.RowsAffected()
		inserted += int(n)
	}
	return inserted, tx.Commit()
}
