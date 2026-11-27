package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gravityblast/playlog/internal/config"
	"github.com/gravityblast/playlog/internal/spotify"
	"github.com/gravityblast/playlog/internal/store"
)

func init() {
	commands["status"] = (*env).status
	commands["schema"] = (*env).schema
}

func (e *env) schema(args []string) error {
	fs := e.newFlagSet("schema", "Print the SQL schema of the database, with a comment on every column.")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Fprint(e.stdout, store.Schema)
	return nil
}

func (e *env) status(args []string) error {
	fs := e.newFlagSet("status", "Show where data is kept, whether you are logged in, and what has been logged.")
	dataDir := dataDirFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := e.resolveDataDir(*dataDir)
	if err != nil {
		return err
	}
	dbPath := filepath.Join(dir, config.DBFileName)
	tokenPath := filepath.Join(dir, config.TokenFileName)
	out := e.stdout

	fmt.Fprintf(out, "Data directory: %s\nDatabase:       %s\n", dir, dbPath)
	switch _, err := spotify.LoadToken(tokenPath); {
	case errors.Is(err, spotify.ErrNotLoggedIn):
		fmt.Fprintln(out, "Spotify:        not logged in (run playlog login)")
	case err != nil:
		fmt.Fprintf(out, "Spotify:        token file unreadable: %v\n", err)
	default:
		fmt.Fprintln(out, "Spotify:        logged in")
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	db := st.DB()
	ctx := context.Background()

	var plays, tracks, albums, artists int
	var first, last sql.NullString
	err = db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM plays), (SELECT count(*) FROM tracks),
		(SELECT count(*) FROM albums), (SELECT count(*) FROM artists),
		(SELECT min(played_at) FROM plays), (SELECT max(played_at) FROM plays)`).
		Scan(&plays, &tracks, &albums, &artists, &first, &last)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nPlays:          %d (%d tracks, %d albums, %d artists)\n", plays, tracks, albums, artists)
	var rules, mine int
	db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM ignored), (SELECT count(*) FROM my_plays)`).Scan(&rules, &mine)
	if rules > 0 {
		fmt.Fprintf(out, "Ignored:        %d plays hidden by %d rules (see playlog ignored); my_plays has %d\n", plays-mine, rules, mine)
	}
	if first.Valid {
		fmt.Fprintf(out, "First play:     %s\nLatest play:    %s\n", localTime(first.String), localTime(last.String))
	}

	var runs, gaps int
	db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(possible_gap), 0) FROM sync_runs`).Scan(&runs, &gaps)
	var lastRun, lastErr, lastOK sql.NullString
	var lastNew sql.NullInt64
	db.QueryRowContext(ctx, `SELECT finished_at, error, new_plays FROM sync_runs ORDER BY id DESC LIMIT 1`).Scan(&lastRun, &lastErr, &lastNew)
	db.QueryRowContext(ctx, `SELECT max(finished_at) FROM sync_runs WHERE error IS NULL`).Scan(&lastOK)

	fmt.Fprintf(out, "\nSyncs:          %d\n", runs)
	if lastRun.Valid {
		result := fmt.Sprintf("ok, %d new", lastNew.Int64)
		if lastErr.Valid {
			result = "FAILED: " + lastErr.String
		}
		fmt.Fprintf(out, "Last sync:      %s (%s)\n", localTime(lastRun.String), result)
	}
	if lastOK.Valid {
		fmt.Fprintf(out, "Last success:   %s\n", localTime(lastOK.String))
	}
	if gaps > 0 {
		fmt.Fprintf(out, "Possible gaps:  %d syncs found only new plays; some plays may be missing (sync more often)\n", gaps)
	}

	rows, err := db.QueryContext(ctx, `SELECT played_at, track, artists FROM plays_full ORDER BY played_at DESC LIMIT 5`)
	if err != nil {
		return err
	}
	defer rows.Close()
	header := false
	for rows.Next() {
		var at, track, who string
		if err := rows.Scan(&at, &track, &who); err != nil {
			return err
		}
		if !header {
			fmt.Fprintln(out, "\nRecent plays:")
			header = true
		}
		fmt.Fprintf(out, "  %s  %s — %s\n", localTime(at), track, who)
	}
	return rows.Err()
}

// localTime shows a stored UTC timestamp in the machine's local time zone.
func localTime(s string) string {
	t, err := time.Parse(store.TimeFormat, s)
	if err != nil {
		return s
	}
	return t.Local().Format("2006-01-02 15:04 MST")
}
