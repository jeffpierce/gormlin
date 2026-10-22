package appdata

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultRootUsesRuledPlatformPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		local := filepath.Join(t.TempDir(), "Local AppData")
		t.Setenv("LOCALAPPDATA", local)
		got, err := DefaultRoot()
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(local, "Gormlin"); got != want {
			t.Fatalf("DefaultRoot() = %q, want %q", got, want)
		}
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".gormlin"); got != want {
		t.Fatalf("DefaultRoot() = %q, want %q", got, want)
	}
}
