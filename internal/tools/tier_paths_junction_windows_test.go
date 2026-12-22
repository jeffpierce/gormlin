//go:build windows

package tools_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func createProjectJunction(t *testing.T, link, target string) {
	t.Helper()
	output, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J failed: %v: %s", err, output)
	}
}

func TestProjectWriteAllowsNewFileBelowJunction(t *testing.T) {
	f := newGitWriteFixture(t)
	target := filepath.Join(f.root, "target")
	sub := filepath.Join(target, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "J")
	createProjectJunction(t, link, target)

	result := f.run(t, map[string]any{"action": "write", "path": filepath.Join("J", "sub", "new.txt"), "content": "allowed"})
	if result.IsError {
		t.Fatalf("write below in-project junction refused: %+v", result)
	}
	if data, err := os.ReadFile(filepath.Join(sub, "new.txt")); err != nil || string(data) != "allowed" {
		t.Fatalf("junction target file missing: data=%q err=%v", data, err)
	}
}

func TestProjectWriteRejectsJunctionIntoGitMetadata(t *testing.T) {
	f := newGitWriteFixture(t)
	gitDir := filepath.Join(f.root, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "J")
	createProjectJunction(t, link, gitDir)

	result := f.run(t, map[string]any{"action": "write", "path": filepath.Join("J", "x"), "content": "blocked"})
	requireGitProtected(t, result)
}

func TestProjectWriteRejectsWriteBelowJunctionIntoGitMetadata(t *testing.T) {
	f := newGitWriteFixture(t)
	gitHooks := filepath.Join(f.root, ".git", "hooks")
	if err := os.MkdirAll(gitHooks, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "J")
	createProjectJunction(t, link, filepath.Join(f.root, ".git"))

	result := f.run(t, map[string]any{"action": "write", "path": filepath.Join("J", "hooks", "x"), "content": "blocked"})
	requireGitProtected(t, result)
}
