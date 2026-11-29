package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/gravityblast/playlog/internal/config"
	"github.com/gravityblast/playlog/internal/importer"
	"github.com/gravityblast/playlog/internal/store"
	"github.com/gravityblast/playlog/internal/syncer"
)

func init() { commands["import"] = (*env).importExport }

const importHelp = `Load your whole listening history from Spotify's "Extended streaming history"
export (Spotify account → Privacy settings → Download your data). Pass the zip
Spotify sends you, or the folder it unzips to.

  playlog import ~/Downloads/my_spotify_data.zip

Only songs played for 30+ seconds are imported (the same plays the live sync
sees). Each new track's album and artists are looked up on Spotify, so you must
be logged in. Plays already in the database are skipped, so it is safe to run
again, e.g. with a newer export.`

func (e *env) importExport(args []string) error {
	fs := e.newFlagSet("import <export.zip or folder>", importHelp)
	dataDir := dataDirFlag(fs)
	minSec := fs.Int("min-seconds", int(importer.DefaultMinPlayed.Seconds()), "skip plays shorter than this")
	dryRun := fs.Bool("dry-run", false, "only count what would be imported; don't call Spotify or change the database")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("import needs the export zip or folder")
	}
	dir, err := e.resolveDataDir(*dataDir)
	if err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(dir, config.DBFileName))
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	im := &importer.Importer{
		Client: e.spotifyClient(), Store: st, TokenPath: filepath.Join(dir, config.TokenFileName),
		MinPlayed: time.Duration(*minSec) * time.Second, DryRun: *dryRun,
		Now: time.Now, Sleep: syncer.SleepContext,
		Progress: func(format string, a ...any) { fmt.Fprintf(e.stderr, "  "+format+"\n", a...) },
	}
	res, err := im.Import(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	w := e.stdout
	fmt.Fprintf(w, "Read %d files: %d plays\n", res.Files, res.Rows)
	fmt.Fprintf(w, "  skipped %d shorter than %ds, %d podcasts/other, %d listed twice, %d already saved\n",
		res.Short, *minSec, res.NotSongs, res.Duplicates, res.AlreadySaved)
	if *dryRun {
		fmt.Fprintf(w, "Dry run: would import %d plays and look up %d new tracks\n", res.NewPlays, res.NewTracks)
		return nil
	}
	fmt.Fprintf(w, "Looked up %d new tracks (%d no longer on Spotify, saved with the export's names)\n", res.NewTracks, res.NotOnSpotify)
	if res.NewPlays > 0 {
		fmt.Fprintf(w, "Imported %d plays, %s → %s\n", res.NewPlays, res.First.Format("2 Jan 2006"), res.Last.Format("2 Jan 2006"))
	} else {
		fmt.Fprintln(w, "Nothing new to import")
	}
	return nil
}
