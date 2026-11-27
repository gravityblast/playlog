package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gravityblast/playlog/internal/config"
	"github.com/gravityblast/playlog/internal/store"
	"github.com/gravityblast/playlog/internal/syncer"
)

func init() { commands["sync"] = (*env).sync }

func (e *env) openSyncer(dataDirFlag string) (*syncer.Syncer, func(), error) {
	dir, err := e.resolveDataDir(dataDirFlag)
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(filepath.Join(dir, config.DBFileName))
	if err != nil {
		return nil, nil, err
	}
	s := &syncer.Syncer{
		Client:    e.spotifyClient(),
		Store:     st,
		TokenPath: filepath.Join(dir, config.TokenFileName),
		Now:       time.Now,
		Sleep:     syncer.SleepContext,
	}
	return s, func() { st.Close() }, nil
}

func (e *env) sync(args []string) error {
	fs := e.newFlagSet("sync", "Fetch your recent plays once, save the new ones, and exit. Good for cron.")
	dataDir := dataDirFlag(fs)
	quiet := fs.Bool("quiet", false, "print nothing unless there is an error or a possible gap")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, closeFn, err := e.openSyncer(*dataDir)
	if err != nil {
		return err
	}
	defer closeFn()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	run, err := s.Sync(ctx)
	if err != nil {
		return err
	}
	e.reportRun(run, *quiet)
	return nil
}

func (e *env) reportRun(run store.Run, quiet bool) {
	if !quiet {
		fmt.Fprintf(e.stdout, "%s fetched %d plays, %d new\n", run.FinishedAt.Format(time.RFC3339), run.Fetched, run.NewPlays)
	}
	if run.PossibleGap {
		fmt.Fprintf(e.stderr, "%s warning: all %d fetched plays were new, so some older plays may have been missed; sync more often\n",
			run.FinishedAt.Format(time.RFC3339), run.Fetched)
	}
}
