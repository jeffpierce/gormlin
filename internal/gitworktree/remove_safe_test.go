package gitworktree

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Git for Windows treats a junction as a directory and deletes what it points
// at (observed with git 2.52.0.windows.1). Remove must unlink it first, so a
// junction to the main checkout's node_modules never costs the main checkout.
func TestRemoveNeverFollowsAJunctionIntoItsTarget(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows feature")
	}
	ctx := context.Background()
	repo := t.TempDir()
	gitT := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	gitT(repo, "init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("node_modules\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitT(repo, "add", "--", ".gitignore")
	gitT(repo, "-c", "user.name=w", "-c", "user.email=w@example.invalid", "commit", "--quiet", "-m", "base")
	path := filepath.Join(t.TempDir(), "wt")
	gitT(repo, "worktree", "add", "--quiet", "-b", "task", path)
	canary := filepath.Join(t.TempDir(), "canary")
	want := []byte("main checkout dependency\n")
	if err := os.MkdirAll(canary, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(canary, "keep.js"), want, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"linked-one", "linked-two"} {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(path, "node_modules", link), canary).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
	}
	var rows bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&rows, nil))
	if err := Remove(ctx, logger, repo, path); err != nil {
		t.Fatal(err)
	}
	if got := rows.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "external worktree reparse points") ||
		!strings.Contains(got, "external_links=") || strings.Count(got, " -> ") != 2 ||
		!strings.Contains(got, "canary") || !strings.Contains(got, "linked-one") || !strings.Contains(got, "linked-two") {
		t.Fatalf("missing path/target WARN for the junction: %s", got)
	}
	got, err := os.ReadFile(filepath.Join(canary, "keep.js"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("junction target damaged by worktree removal: %q err=%v", got, err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("worktree still exists")
	}
	if out, _ := exec.Command("git", "-C", repo, "branch", "--list", "task").CombinedOutput(); !strings.Contains(string(out), "task") {
		t.Fatal("branch not kept")
	}
}

// Remove never deletes a folder git does not register as a linked worktree.
func TestRemoveRefusesAnUnregisteredFolder(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "--quiet", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	stray := filepath.Join(t.TempDir(), "stray")
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stray, "mine.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(context.Background(), nil, repo, stray); err == nil {
		t.Fatal("unregistered folder removal was not refused")
	}
	if _, err := os.Stat(filepath.Join(stray, "mine.txt")); err != nil {
		t.Fatalf("unregistered folder touched: %v", err)
	}
}
