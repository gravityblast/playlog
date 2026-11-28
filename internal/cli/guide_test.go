package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuidePrintsWholeREADME(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	e, out := testEnv(t, strings.NewReader(""), map[string]string{"PLAYLOG_DATA_DIR": dir}, "http://unused", http.DefaultClient)
	e.readme = string(readme)
	if err := e.run([]string{"guide"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "Database: "+filepath.Join(dir, "playlog.db")) {
		t.Errorf("guide missing database path:\n%s", got[:300])
	}
	if !strings.HasSuffix(got, string(readme)) {
		t.Error("guide should end with the full README")
	}
	// The header points at these sections; make sure they still exist.
	for _, heading := range []string{"## The data", "## Commands", "playlog ignore"} {
		if !strings.Contains(string(readme), heading) {
			t.Errorf("README no longer contains %q, which the guide header refers to", heading)
		}
	}
}

func TestGuideWithoutREADME(t *testing.T) {
	e, _ := testEnv(t, strings.NewReader(""), nil, "http://unused", http.DefaultClient)
	if err := e.run([]string{"guide"}); err == nil {
		t.Fatal("expected error when the README is missing")
	}
}
