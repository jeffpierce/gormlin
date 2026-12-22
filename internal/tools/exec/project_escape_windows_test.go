//go:build windows

package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A command cannot move a protected place, or a folder above it, to a name the
// next command may read.
func TestProjectWindowsProtectedPlacesCannotBeMoved(t *testing.T) {
	w := newProjectWorld(t)
	secrets := filepath.Join(w.project, "secrets")
	secret := filepath.Join(secrets, "deep", "sa.json")
	w.file(t, secret, "fixture-credential")
	w.denied = append(w.denied, secret)
	for _, action := range []string{
		"rename=" + secret + "|" + filepath.Join(w.project, "copy.json"),
		"link=" + secret + "|" + filepath.Join(w.project, "copy.json"),
		"rename=" + filepath.Join(secrets, "deep") + "|" + filepath.Join(secrets, "d2"),
		"rename=" + secrets + "|" + filepath.Join(w.project, "s2"),
		"remove=" + secrets,
		"write=" + secret,
	} {
		if got := w.try(t, action)[action]; got == "ok" {
			t.Errorf("%s went through", action)
		} else {
			t.Logf("%s -> %s", action, got)
		}
		find := "find=" + w.project
		if got := w.try(t, find)[find]; got != "ok" {
			t.Errorf("after %s: %s", action, got)
		}
		if data, err := os.ReadFile(secret); err != nil || string(data) != "fixture-credential" {
			t.Fatalf("after %s the protected file is not in its place: %q %v", action, data, err)
		}
	}
	// The folders above stay ordinary folders.
	inside := filepath.Join(secrets, "deep")
	for _, action := range []string{"write=" + filepath.Join(inside, "a"), "rename=" + filepath.Join(inside, "a") + "|" + filepath.Join(w.project, "b"),
		"mkdir=" + filepath.Join(inside, "sub"), "rename=" + filepath.Join(inside, "sub") + "|" + filepath.Join(secrets, "moved"), "remove=" + filepath.Join(secrets, "moved")} {
		if got := w.try(t, action)[action]; got != "ok" {
			t.Errorf("%s -> %s", action, got)
		}
	}
	// Nothing of Gormlin holds the folder once the commands have ended.
	if err := os.Rename(secrets, filepath.Join(w.project, "mine")); err != nil {
		t.Errorf("the folder is still held: %v", err)
	}
}

// A place that is not there yet cannot be prepared by a command.
func TestProjectWindowsProtectedPlaceNotThereYet(t *testing.T) {
	w := newProjectWorld(t)
	later, top := filepath.Join(w.project, "later", "deep", "sa.json"), filepath.Join(w.project, "top.json")
	w.denied = append(w.denied, later, top)
	for _, action := range []string{"mkdir=" + filepath.Dir(later), "write=" + top, "mkdir=" + strings.ToUpper(filepath.Join(w.project, "later"))} {
		if got := w.try(t, action)[action]; got == "ok" {
			t.Errorf("%s went through", action)
		} else {
			t.Logf("%s -> %s", action, got)
		}
	}
}
