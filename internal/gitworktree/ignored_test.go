package gitworktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// From inside a linked checkout, Inspect records the shared git directory of the
// main repository, which outlives the linked checkout.
func TestInspectInLinkedCheckoutRecordsCommonGitDir(t *testing.T) {
	main := t.TempDir()
	gitIn(t, main, "init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(main, "f.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "add", "--", "f.txt")
	gitIn(t, main, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "-m", "base")
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, main, "worktree", "add", "--quiet", "-b", "linked-branch", linked)
	base, found, err := Inspect(context.Background(), nil, linked)
	if err != nil || !found {
		t.Fatalf("inspect: found=%v err=%v", found, err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(main, ".git"))
	got, _ := filepath.EvalSymlinks(base.CommonDir)
	if got != want {
		t.Fatalf("CommonDir=%q want %q", base.CommonDir, filepath.Join(main, ".git"))
	}
}

func TestReproducibleIgnoredIsOnlyBuildOutputAndInstructionCopies(t *testing.T) {
	for p, want := range map[string]bool{"out/": true, "out/gormlin.exe": true, "CLAUDE.md": true, "AGENTS.md": true,
		"notes.txt": false, "deep/notes.txt": false, "outside/": false, "frontend/out/x": false, "node_modules/": false} {
		if got := ReproducibleIgnored(p); got != want {
			t.Errorf("ReproducibleIgnored(%q)=%v want %v", p, got, want)
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}
