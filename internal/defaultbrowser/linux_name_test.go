//go:build linux

package defaultbrowser

import (
	"os"
	"path/filepath"
	"testing"
)

// The Admin row showed the desktop file ID ("google-chrome.desktop") instead
// of the name the desktop shows. The user's data directory wins over the
// system ones, and only the [Desktop Entry] group's Name counts.
func TestDesktopNameFollowsXDGOrder(t *testing.T) {
	home, system := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_DATA_DIRS", system)
	write := func(base, body string) {
		dir := filepath.Join(base, "applications")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "web.desktop"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(system, "[Desktop Entry]\nName=System Browser\n")
	if name, err := desktopName("web.desktop"); err != nil || name != "System Browser" {
		t.Fatalf("system entry: %q %v", name, err)
	}
	write(home, "[Desktop Action new]\nName=New Window\n[Desktop Entry]\nType=Application\nName=Home Browser\n")
	if name, err := desktopName("web.desktop"); err != nil || name != "Home Browser" {
		t.Fatalf("home entry: %q %v; want Home Browser", name, err)
	}
	if _, err := desktopName("missing.desktop"); err == nil {
		t.Fatal("missing desktop file reported a name")
	}
}
