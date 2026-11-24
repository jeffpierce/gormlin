//go:build !windows

package downloadfolder

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Default is ~/Downloads on macOS. On Linux it is XDG_DOWNLOAD_DIR from the
// environment or ~/.config/user-dirs.dirs (what file managers use), else
// ~/Downloads.
func Default() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.Join(errors.New("home folder unknown"), err)
	}
	if runtime.GOOS == "linux" {
		if dir := expandXDG(os.Getenv("XDG_DOWNLOAD_DIR"), home); dir != "" {
			return dir, nil
		}
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			config = filepath.Join(home, ".config")
		}
		if dir := userDirsDownload(filepath.Join(config, "user-dirs.dirs"), home); dir != "" {
			return dir, nil
		}
	}
	return filepath.Join(home, "Downloads"), nil
}

func userDirsDownload(path, home string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if value, ok := strings.CutPrefix(line, "XDG_DOWNLOAD_DIR="); ok {
			return expandXDG(strings.Trim(value, `"`), home)
		}
	}
	return ""
}

func expandXDG(value, home string) string {
	value = strings.ReplaceAll(value, "$HOME", home)
	if !filepath.IsAbs(value) || filepath.Clean(value) == filepath.Clean(home) {
		return "" // user-dirs uses $HOME itself to mean "disabled"
	}
	return value
}
