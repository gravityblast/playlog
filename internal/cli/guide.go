package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gravityblast/playlog/internal/config"
)

func init() { commands["guide"] = (*env).guide }

// guide prints the whole README, headed by the real database path, so an LLM
// (or a person) has everything needed to query the data and run commands.
func (e *env) guide(args []string) error {
	fs := e.newFlagSet("guide", "Print the README with the path to your database at the top.\nHand the output to an LLM together with your question.")
	dataDir := dataDirFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(e.readme) == "" {
		return errors.New("the README is not included in this build")
	}
	dir, err := config.DataDir(*dataDir, e.getenv)
	if err != nil {
		return err
	}
	db := filepath.Join(dir, config.DBFileName)
	fmt.Fprintf(e.stdout, `# playlog guide (playlog %s)

Database: %s
Open it with: sqlite3 %q

For questions about the data, read the section "The data" below and use the
my_plays view. To ignore an artist, track, album or playlist, use the
"playlog ignore" command described under "Commands".

---

`, e.version, db, db)
	fmt.Fprint(e.stdout, e.readme)
	return nil
}
