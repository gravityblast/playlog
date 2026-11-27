package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gravityblast/playlog/internal/spotify"
)

func init() { commands["run"] = (*env).runLoop }

const (
	defaultInterval = 15 * time.Minute
	minInterval     = time.Minute
)

func (e *env) runLoop(args []string) error {
	fs := e.newFlagSet("run", "Keep running and sync every --interval until stopped. Good for systemd.")
	dataDir := dataDirFlag(fs)
	interval := fs.Duration("interval", defaultInterval, "time between syncs (at least 1m); keep it under ~2h so no plays are missed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *interval < minInterval {
		return fmt.Errorf("--interval must be at least %s", minInterval)
	}
	s, closeFn, err := e.openSyncer(*dataDir)
	if err != nil {
		return err
	}
	defer closeFn()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(e.stdout, "%s playlog %s: syncing every %s\n", time.Now().Format(time.RFC3339), e.version, *interval)
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		syncCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		run, err := s.Sync(syncCtx)
		cancel()
		switch {
		case errors.Is(err, spotify.ErrNotLoggedIn):
			return err // nothing will work until the user logs in
		case ctx.Err() != nil:
			fmt.Fprintf(e.stdout, "%s stopping\n", time.Now().Format(time.RFC3339))
			return nil
		case err != nil:
			fmt.Fprintf(e.stderr, "%s sync failed: %v\n", time.Now().Format(time.RFC3339), err)
		default:
			e.reportRun(run, false)
		}
		select {
		case <-ctx.Done():
			fmt.Fprintf(e.stdout, "%s stopping\n", time.Now().Format(time.RFC3339))
			return nil
		case <-ticker.C:
		}
	}
}
