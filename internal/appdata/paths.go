// Package appdata resolves Gormlin's per-user data root and adopts an explicit
// existing profile into an uninitialized root.
package appdata

import (
	"errors"
	"os"
	"path/filepath"
)

// DefaultRoot returns the release data root for the current operating system.
func DefaultRoot() (string, error) {
	return defaultRoot()
}

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if home == "" {
		return "", errors.New("appdata: home directory is empty")
	}
	return filepath.Clean(home), nil
}
