//go:build windows

package appdata

import (
	"os"
	"path/filepath"
)

func defaultRoot() (string, error) {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "Gormlin"), nil
	}
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "AppData", "Local", "Gormlin"), nil
}
