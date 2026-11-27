// Command playlog keeps a local SQLite log of everything you play on Spotify.
package main

import (
	_ "embed"
	"fmt"
	"os"

	"github.com/gravityblast/playlog/internal/cli"
)

// Set at build time with -ldflags "-X main.version=...".
var version = "dev"

// The README holds the data reference that "playlog guide" prints.
//
//go:embed README.md
var readme string

func main() {
	if err := cli.Run(os.Args[1:], version, readme); err != nil {
		fmt.Fprintln(os.Stderr, "playlog:", err)
		os.Exit(1)
	}
}
