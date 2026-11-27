package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gravityblast/playlog/internal/config"
)

func init() { commands["guide"] = (*env).guide }

const (
	guideStart = "## The data\n"
	guideEnd   = "## Build from source\n"
)

// guide prints the README's data reference with the real database path, so an
// LLM (or a person) can query the database without reading anything else.
func (e *env) guide(args []string) error {
	fs := e.newFlagSet("guide", "Print how the data is organised, with example queries and limits.\nHand the output to an LLM together with your question.")
	dataDir := dataDirFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	section, err := guideSection(e.readme)
	if err != nil {
		return err
	}
	dir, err := config.DataDir(*dataDir, e.getenv)
	if err != nil {
		return err
	}
	db := filepath.Join(dir, config.DBFileName)
	fmt.Fprintf(e.stdout, `# playlog data guide (playlog %s)

Database: %s
Open it with: sqlite3 %q
Use the my_plays view for questions about the user's own listening.
Run "playlog schema" for the full SQL schema.

`, e.version, db, db)
	fmt.Fprint(e.stdout, section)
	return nil
}

// guideSection returns the README from "## The data" up to "## Build from source".
func guideSection(readme string) (string, error) {
	start := strings.Index(readme, guideStart)
	if start < 0 {
		return "", errors.New("data guide not found in this build")
	}
	section := readme[start:]
	if end := strings.Index(section, guideEnd); end >= 0 {
		section = section[:end]
	}
	return strings.TrimRight(section, "\n") + "\n", nil
}
