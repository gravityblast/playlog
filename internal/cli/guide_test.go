package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuideUsesRealREADME(t *testing.T) {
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
	for _, want := range []string{
		filepath.Join(dir, "playlog.db"),
		"## The data",
		"**`my_plays`**",
		"### Example queries",
		"## Limits",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("guide missing %q", want)
		}
	}
	for _, notWant := range []string{"## Install", "## Build from source"} {
		if strings.Contains(got, notWant) {
			t.Errorf("guide should not include %q", notWant)
		}
	}
}

func TestGuideMissingSection(t *testing.T) {
	if _, err := guideSection("# nothing here"); err == nil {
		t.Fatal("expected error")
	}
}
