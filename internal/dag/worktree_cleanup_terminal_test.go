package dag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompletedTerminalWorktreeRemovedButBranchRetained(t *testing.T) {
	f := newCleanupFixture(t, "completed-run", "completed", "cleanup_pending")
	tip := cleanupCommand(t, f.repo, "rev-parse", "refs/heads/"+f.worktree.Branch)
	if err := f.store.cleanupTerminalRun(context.Background(), "completed-run"); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatal("completed terminal worktree directory remains")
	}
	list := cleanupCommand(t, f.repo, "worktree", "list", "--porcelain")
	if strings.Contains(list, "worktree "+f.worktree.Path+"\n") {
		t.Fatalf("Git still registers removed path: %s", list)
	}
	if got := cleanupCommand(t, f.repo, "rev-parse", "refs/heads/"+f.worktree.Branch); got != tip {
		t.Fatalf("branch tip %s, want retained commit %s", got, tip)
	}
}

func TestDirtyTerminalWorktreeIsRetainedWithTypedRecord(t *testing.T) {
	f := newCleanupFixture(t, "dirty-run", "failed", "active")
	cleanupWrite(t, filepath.Join(f.worktree.Path, "untracked-source.go"), "package source\n")
	if err := f.store.cleanupTerminalRun(context.Background(), "dirty-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("dirty worktree was removed")
	}
	run, err := f.store.copyRun("dirty-run")
	if err != nil {
		t.Fatal(err)
	}
	record := run.task("task1").Attempts[0].Worktree.Cleanup
	if record == nil || record.RunID != "dirty-run" || record.TaskID != "task1" || record.AttemptID != "attempt1" ||
		record.Path != f.worktree.Path || record.Cause != cleanupDirtyCause || record.UncommittedPaths != 1 || record.RecordedAt == "" {
		t.Fatalf("typed dirty record = %+v", record)
	}
	wire, err := attemptSnapshot(run.task("task1").Attempts[0])
	if err != nil || wire.Worktree == nil || wire.Worktree.Cleanup == nil || wire.Worktree.Cleanup.UncommittedPaths != 1 {
		t.Fatalf("dirty cleanup record is not shown by DAG status: %+v err=%v", wire.Worktree, err)
	}
}

func TestTopLevelOutOnlyIsRemovedBeforeWorktreeRemoval(t *testing.T) {
	f := newCleanupFixture(t, "out-run", "failed", "active")
	if err := os.MkdirAll(filepath.Join(f.worktree.Path, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, filepath.Join(f.worktree.Path, "out", "gormlin.exe"), "build output")
	if err := f.store.cleanupTerminalRun(context.Background(), "out-run"); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatal("worktree with only top-level out/ was retained")
	}
}
