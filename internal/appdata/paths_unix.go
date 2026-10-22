//go:build darwin || linux

package appdata

import "path/filepath"

func defaultRoot() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gormlin"), nil
}
