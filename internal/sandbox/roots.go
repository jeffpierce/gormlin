package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// maskedRoots are the existing paths a child never reads: the data root,
// configured extra roots and this platform's credential stores. Paths that do
// not exist cannot be read and are left out.
func (c *Confiner) maskedRoots() []string {
	candidates := append([]string{c.DataRoot}, c.DenyRead...)
	candidates = append(candidates, credentialStores()...)
	var out []string
	seen := map[string]bool{}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil || seen[real] {
			continue
		}
		seen[real] = true
		out = append(out, real)
	}
	return out
}

func credentialStores() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		return []string{filepath.Join(home, "Library", "Keychains"), "/Library/Keychains"}
	case "linux":
		// The whole user runtime folder is hidden: it holds the desktop D-Bus
		// session bus and the keyring and wallet sockets reached through it.
		out := []string{
			filepath.Join(home, ".local", "share", "keyrings"),
			filepath.Join(home, ".local", "share", "kwalletd"),
			filepath.Join(home, ".gnome2", "keyrings"),
			filepath.Join("/run/user", strconv.Itoa(os.Getuid())),
		}
		if run := os.Getenv("XDG_RUNTIME_DIR"); run != "" {
			out = append(out, run)
		}
		return out
	}
	return nil
}

// within reports whether child is parent or lies under it.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
