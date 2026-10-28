package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreferredProfileSelectsExistingFolderWithoutMovingIt(t *testing.T) {
	home := t.TempDir()
	if root, err := readPreferredProfileRoot(home); err != nil || root != "" {
		t.Fatalf("absent selector: %q, %v", root, err)
	}
	root := filepath.Join(home, "operator")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, preferredProfileFile), []byte(root+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readPreferredProfileRoot(home)
	if err != nil || got != root {
		t.Fatalf("selected root: %q, %v", got, err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if _, err := readPreferredProfileRoot(home); err == nil {
		t.Fatal("missing selected profile silently fell back to first run")
	}
}
