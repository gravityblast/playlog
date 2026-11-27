// Package cli implements the playlog command-line interface.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/gravityblast/playlog/internal/spotify"
)

const usage = `playlog keeps a local SQLite log of everything you play on Spotify.

Usage:
  playlog <command> [flags]

Commands:
  login     connect your Spotify account (once)
  sync      fetch new plays once and exit (for cron)
  run       keep running and sync every few minutes (for systemd)
  status    show what has been logged so far
  schema    print the database schema
  version   print the version

Run "playlog <command> -h" for the flags of a command.
`

// env holds what commands need from the outside world, so tests can replace it.
type env struct {
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	getenv  func(string) string
	version string
	// newClient builds the Spotify client; tests point it at a fake server.
	newClient func() *spotify.Client
}

func (e *env) spotifyClient() *spotify.Client {
	if e.newClient != nil {
		return e.newClient()
	}
	return spotify.New()
}

// Run parses args and runs the matching command.
func Run(args []string, version string) error {
	e := &env{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv, version: version}
	return e.run(args)
}

func (e *env) run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(e.stderr, usage)
		return errors.New("no command given")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "-v", "--version":
		fmt.Fprintln(e.stdout, "playlog", e.version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(e.stdout, usage)
		return nil
	}
	f, ok := commands[cmd]
	if !ok {
		fmt.Fprint(e.stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	return f(e, rest)
}

var commands = map[string]func(*env, []string) error{}

// newFlagSet returns a flag set that prints errors to stderr and doesn't exit.
func (e *env) newFlagSet(name, summary string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		fmt.Fprintf(e.stderr, "Usage: playlog %s [flags]\n\n%s\n\nFlags:\n", name, summary)
		fs.PrintDefaults()
	}
	return fs
}
