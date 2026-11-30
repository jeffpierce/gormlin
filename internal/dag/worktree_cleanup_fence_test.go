package dag

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

func realRemove(ctx context.Context, log *slog.Logger, repo, path string) error {
	return gitworktree.Remove(ctx, log, repo, path)
}

// A nested run saved after the sweep indexed the runs, at the moment the
// removal fence is taken, still keeps its parent checkout: the nested-run check
// under the fence reads live state, not the index built earlier.
func TestNestedRunSavedAfterIndexKeepsCheckout(t *testing.T) {
	f := newCleanupFixture(t, "parent-run", "failed", "active")
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(true))
	f.store.SetCommandJobActivityReader(cleanupActivityReader{onFence: func() {
		// What DAG creation does: save the run, then count it.
		insertNestedRun(t, f, "late-nested-run", "running")
		f.store.checkouts.inserts.Add(1)
	}})
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatalf("checkout of a run with a live nested run was removed: %s", f.logText.String())
	}
	if !strings.Contains(f.logText.String(), "cause=nested_run_not_terminal") {
		t.Fatalf("keep was not explained: %s", f.logText.String())
	}
}

// A run creation that already claimed the checkout keeps it, and once the claim
// is released the next sweep may remove it.
func TestRunCreationInFlightKeepsCheckout(t *testing.T) {
	f := newCleanupFixture(t, "parent-run", "failed", "active")
	var release func()
	sub := filepath.Join(f.worktree.Path, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	f.store.SetCommandJobActivityReader(cleanupActivityReader{onFence: func() {
		var err error
		if release, err = f.store.claimCheckout(context.Background(), sub); err != nil {
			t.Error(err)
		}
	}})
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=run_create_in_progress_for_checkout") {
		t.Fatalf("checkout with a run creation in flight: remains=%v logs=%s", f.hasPath(), f.logText.String())
	}
	release()
	f.store.SetCommandJobActivityReader(cleanupActivityReader{})
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatalf("checkout remains after the claim was released: %s", f.logText.String())
	}
}

// A run creation that arrives while the checkout is being removed is refused
// with a typed cause instead of saving a run whose git base is disappearing.
func TestRunCreationDuringRemovalIsRefused(t *testing.T) {
	f := newCleanupFixture(t, "parent-run", "failed", "active")
	var refusal error
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		_, refusal = f.store.claimCheckout(ctx, f.worktree.Path)
		return realRemove(ctx, log, repo, path)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if refusal == nil || !strings.Contains(refusal.Error(), "being cleaned up") {
		t.Fatalf("creation during removal was not refused: %v", refusal)
	}
	if f.hasPath() {
		t.Fatalf("clean checkout was not removed: %s", f.logText.String())
	}
	if !strings.Contains(f.logText.String(), "cause=worker_checkout_being_removed") {
		t.Fatalf("refusal was not logged with its cause: %s", f.logText.String())
	}
	// Once removal is over the checkout is gone, and a claim on it is refused as
	// stale (not as "being removed") so no run is saved against a missing folder.
	if release, err := f.store.claimCheckout(context.Background(), f.worktree.Path); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		if release != nil {
			release()
		}
		t.Fatalf("claim after removal: %v", err)
	}
}

// A nested run recorded without the repository's common git directory cannot be
// read once its base checkout is gone, so its parent checkout stays.
func TestNestedRunWithoutCommonDirKeepsCheckout(t *testing.T) {
	f := newCleanupFixture(t, "parent-run", "failed", "active")
	base, _, err := gitworktree.Inspect(context.Background(), slog.Default(), f.worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	base.CommonDir = ""
	writeNestedRunBase(t, f, "legacy-nested-run", "completed", base)
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=nested_run_repository_not_durable") {
		t.Fatalf("remains=%v logs=%s", f.hasPath(), f.logText.String())
	}
}

// Ignored files git status does not show are still work: a handwritten ignored
// file at the top level, or nested in folders, keeps the whole checkout intact.
func TestIgnoredUserFilesKeepCheckoutIntact(t *testing.T) {
	for _, rel := range []string{"notes.scratch", filepath.Join("deep", "er", "notes.scratch")} {
		t.Run(rel, func(t *testing.T) {
			f := newCleanupFixture(t, "ignored-notes-run", "completed", "active")
			cleanupWrite(t, filepath.Join(f.worktree.Path, ".gitignore"), "*.scratch\n/out/\n")
			cleanupGit(t, f.worktree.Path, "add", "--", ".gitignore")
			cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "ignore rules")
			notes := filepath.Join(f.worktree.Path, rel)
			if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
				t.Fatal(err)
			}
			cleanupWrite(t, notes, "hand-written, ignored, uncommitted\n")
			// Build output next to it does not make the checkout removable.
			if err := os.MkdirAll(filepath.Join(f.worktree.Path, "out"), 0o700); err != nil {
				t.Fatal(err)
			}
			cleanupWrite(t, filepath.Join(f.worktree.Path, "out", "gormlin.exe"), "build output")
			if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(notes); err != nil || string(got) != "hand-written, ignored, uncommitted\n" {
				t.Fatalf("ignored user file was lost: %q err=%v logs=%s", got, err, f.logText.String())
			}
			run, err := f.store.copyRun("ignored-notes-run")
			if err != nil {
				t.Fatal(err)
			}
			record := run.task("task1").Attempts[0].Worktree
			if record.State != "retained_dirty" || record.Cleanup == nil || record.Cleanup.Cause != cleanupIgnoredCause {
				t.Fatalf("ignored file not recorded as the cause: %+v cleanup=%+v", record, record.Cleanup)
			}
			if !strings.Contains(f.logText.String(), "first_ignored_path=") || !strings.Contains(f.logText.String(), "cause_type=worktree_ignored_files_not_build_output") {
				t.Fatalf("retention does not name the ignored path: %s", f.logText.String())
			}
		})
	}
}

// The common git directory discovered when the run's base was recorded is what
// artifact reads and review offers receive.
func TestWorktreeOriginCarriesTheRecordedCommonGitDirectory(t *testing.T) {
	f := newCleanupFixture(t, "origin-run", "completed", "active")
	if f.base.CommonDir == "" {
		t.Fatal("Inspect did not record the common git directory")
	}
	origin, err := f.store.WorktreeOfAttempt(context.Background(), "origin-run", "task1", "attempt1")
	if err != nil || origin == nil || origin.CommonDir != f.base.CommonDir {
		t.Fatalf("origin=%+v err=%v want common dir %q", origin, err, f.base.CommonDir)
	}
}
