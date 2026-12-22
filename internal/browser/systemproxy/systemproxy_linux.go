package systemproxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// configured looks where Chromium does: the desktop's own setting, then the
// environment. A desktop without a setting to read has none.
func configured() (string, error) {
	if out, err := exec.Command("gsettings", "get", "org.gnome.system.proxy", "mode").Output(); err == nil {
		switch strings.Trim(strings.TrimSpace(string(out)), "'") {
		case "manual":
			return "fixed", nil
		case "auto":
			return "script", nil
		}
	}
	if folder, err := os.UserConfigDir(); err == nil && strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "KDE") {
		if raw, err := os.ReadFile(filepath.Join(folder, "kioslaverc")); err == nil {
			if kind := kdeProxy(string(raw)); kind != "" {
				return kind, nil
			}
		}
	}
	return environmentProxy(os.Getenv), nil
}
