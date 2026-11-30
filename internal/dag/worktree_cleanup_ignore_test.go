package dag

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An older checkout's base commit may not ignore /out/. Its build output then
// shows as untracked; Gormlin cannot tell it from hand-made work, so the
// checkout is retained with every file intact.
func TestUntrackedOutputInCheckoutWithoutIgnoreRuleIsRetainedIntact(t *testing.T) {
	f := newCleanupFixture(t, "unignored-output-run", "failed", "active")
	output := filepath.Join(f.worktree.Path, "out", "gormlin.exe")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, output, "build output")
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != "build output" {
		t.Fatalf("untracked output was deleted or changed: %q err=%v logs=%s", got, err, f.logText.String())
	}
	run, err := f.store.copyRun("unignored-output-run")
	if err != nil {
		t.Fatal(err)
	}
	if state := run.task("task1").Attempts[0].Worktree.State; state != "retained_dirty" {
		t.Fatalf("worktree state = %q, want retained_dirty", state)
	}
}
