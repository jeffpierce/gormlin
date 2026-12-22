package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// Two commands that need the same place held: it stays until both have ended,
// what the project has itself is not touched, and a folder in use is kept.
func TestHoldPlaceIsSharedAndLeavesNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "own"), 0o700); err != nil {
		t.Fatal(err)
	}
	place := filepath.Join(root, "own", "later", "sa.json")
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }
	first, ours, err := holdPlace(root, place)
	if err != nil || !ours || !there(place) {
		t.Fatalf("not held: %v %v", ours, err)
	}
	second, ours, err := holdPlace(root, place)
	if err != nil || !ours {
		t.Fatalf("the second command takes it for the project's own: %v %v", ours, err)
	}
	first()
	first()
	if !there(place) {
		t.Fatal("removed while a command needs it")
	}
	if err := os.WriteFile(filepath.Join(root, "own", "later", "made.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	second()
	if there(place) || !there(filepath.Join(root, "own", "later", "made.txt")) || len(held.users) != 0 {
		t.Errorf("left behind or lost: place %v, users %v", there(place), held.users)
	}
	release, ours, err := holdPlace(root, filepath.Join(root, "own", "later", "made.txt", "x"))
	if err != nil || ours {
		t.Errorf("a place below a file: %v %v", ours, err)
	}
	release()
}
