// Package config resolves where playlog keeps its files.
package config

import (
	"os"
	"path/filepath"
)

const (
	appName       = "playlog"
	DBFileName    = "playlog.db"
	TokenFileName = "token.json"
)

// DataDir returns the directory for the database and the token, in this order:
// the flag value, $PLAYLOG_DATA_DIR, $XDG_DATA_HOME/playlog if XDG_DATA_HOME is
// set, then ~/.playlog.
func DataDir(flagValue string, getenv func(string) string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	if v := getenv("PLAYLOG_DATA_DIR"); v != "" {
		return filepath.Abs(v)
	}
	if v := getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(v, appName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "."+appName), nil
}

// EnsureDir creates dir, readable only by the current user.
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}
