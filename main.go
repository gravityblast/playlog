// Command playlog keeps a local SQLite log of everything you play on Spotify.
package main

import (
	"fmt"
	"os"

	"github.com/gravityblast/playlog/internal/cli"
)

// Set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := cli.Run(os.Args[1:], version); err != nil {
		fmt.Fprintln(os.Stderr, "playlog:", err)
		os.Exit(1)
	}
}
