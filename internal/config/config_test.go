package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataDirOrder(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	check := func(flag, want string) {
		t.Helper()
		got, err := DataDir(flag, getenv)
		if err != nil || got != want {
			t.Fatalf("DataDir(%q) with %v = %q, %v; want %q", flag, env, got, err, want)
		}
	}

	check("", filepath.Join(home, ".playlog"))

	env["XDG_DATA_HOME"] = "/xdg"
	check("", filepath.Join("/xdg", "playlog"))

	env["PLAYLOG_DATA_DIR"] = "/env/dir"
	check("", "/env/dir")

	check("/flag/dir", "/flag/dir")
}
