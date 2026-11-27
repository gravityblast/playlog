// Package config resolves where playlog keeps its files.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const (
	appName       = "playlog"
	DBFileName    = "playlog.db"
	TokenFileName = "token.json"
)

// DataDir returns the directory for the database and the token, in this order:
// the flag value, $PLAYLOG_DATA_DIR, then the platform default
// ($XDG_DATA_HOME/playlog or ~/.local/share/playlog on Linux,
// ~/Library/Application Support/playlog on macOS, %LocalAppData%\playlog on Windows).
func DataDir(flagValue string, getenv func(string) string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	if v := getenv("PLAYLOG_DATA_DIR"); v != "" {
		return filepath.Abs(v)
	}
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", appName), nil
	case "windows":
		if v := getenv("LocalAppData"); v != "" {
			return filepath.Join(v, appName), nil
		}
		return "", errors.New("LocalAppData is not set; use --data-dir")
	default:
		if v := getenv("XDG_DATA_HOME"); v != "" {
			return filepath.Join(v, appName), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", appName), nil
	}
}

// EnsureDir creates dir, readable only by the current user.
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}
