package dag

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// commitIgnoreRules commits a .gitignore in the checkout so out/ is ignored and
// git status stays clean around it.
func commitIgnoreRules(t *testing.T, f *cleanupFixture) {
	t.Helper()
	cleanupWrite(t, filepath.Join(f.worktree.Path, ".gitignore"), "/out/\n")
	cleanupGit(t, f.worktree.Path, "add", "--", ".gitignore")
	cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "ignore rules")
}

// Hidden tracked edits: a file with the assume-unchanged or skip-worktree bit,
// edited, shows an empty git status. The sweep must still keep the checkout and
// the edit, and say why.
func TestSweepKeepsHiddenTrackedEdits(t *testing.T) {
	for _, bit := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(bit, func(t *testing.T) {
			f := newCleanupFixture(t, "hidden-run", "completed", "active")
			edited := filepath.Join(f.worktree.Path, "base.txt")
			cleanupGit(t, f.worktree.Path, "update-index", bit, "--", "base.txt")
			cleanupWrite(t, edited, "uncommitted edit git cannot see\n")
			if status := cleanupGit(t, f.worktree.Path, "status", "--porcelain"); status != "" {
				t.Fatalf("fixture is wrong: git status shows %q, the edit is meant to be hidden", status)
			}
			if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(edited); err != nil || string(got) != "uncommitted edit git cannot see\n" {
				t.Fatalf("hidden tracked edit was lost: %q err=%v logs=%s", got, err, f.logText.String())
			}
			logs := f.logText.String()
			if !strings.Contains(logs, "cause_type=worktree_hidden_tracked_edits_possible") || !strings.Contains(logs, "first_hidden_path=") {
				t.Fatalf("keep was not explained: %s", logs)
			}
		})
	}
}

// A nested repository is never deleted with its parent checkout. Case 1: a run
// was started in an independent repository under the parent's ignored out/;
// its recorded common git directory is inside the checkout, so it is not proof
// the branches outlive it. Case 2: no run mentions the repository at all; it is
// found in the ignored output and keeps the checkout.
func TestSweepKeepsNestedRepositoryUnderIgnoredOutput(t *testing.T) {
	setup := func(t *testing.T) (*cleanupFixture, string) {
		f := newCleanupFixture(t, "parent-run", "failed", "active")
		commitIgnoreRules(t, f)
		nested := filepath.Join(f.worktree.Path, "out", "repo")
		if err := os.MkdirAll(nested, 0o700); err != nil {
			t.Fatal(err)
		}
		cleanupGit(t, nested, "init", "--quiet", "-b", "main")
		cleanupWrite(t, filepath.Join(nested, "work.txt"), "independent repo\n")
		cleanupGit(t, nested, "add", "--", "work.txt")
		cleanupGit(t, nested, "-c", "user.name=w", "-c", "user.email=w@example.invalid", "commit", "--quiet", "-m", "nested work")
		cleanupGit(t, nested, "branch", "gormlin/nested-run/nattempt")
		if status := cleanupGit(t, f.worktree.Path, "status", "--porcelain"); status != "" {
			t.Fatalf("fixture is wrong: parent status %q", status)
		}
		return f, nested
	}
	assertNestedReadable := func(t *testing.T, f *cleanupFixture, nested string) {
		t.Helper()
		if !f.hasPath() {
			t.Fatalf("parent checkout was removed with its nested repository: %s", f.logText.String())
		}
		if out := cleanupGit(t, nested, "rev-parse", "--verify", "refs/heads/gormlin/nested-run/nattempt^{commit}"); len(out) != 40 {
			t.Fatalf("nested branch unreadable: %q", out)
		}
	}
	t.Run("nested run recorded the repository inside the checkout", func(t *testing.T) {
		f, nested := setup(t)
		base, found, err := gitworktree.Inspect(context.Background(), slog.Default(), nested)
		if err != nil || !found {
			t.Fatalf("inspect nested repo: found=%v err=%v", found, err)
		}
		run := nestedRunDoc(f, "nested-run", "completed", base)
		run.Workspace.Selection.Path = nested
		writeRun(t, f, run)
		if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertNestedReadable(t, f, nested)
		if !strings.Contains(f.logText.String(), "cause=nested_run_repository_inside_checkout") {
			t.Fatalf("keep was not explained: %s", f.logText.String())
		}
	})
	t.Run("repository in ignored output that no run mentions", func(t *testing.T) {
		f, nested := setup(t)
		if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertNestedReadable(t, f, nested)
		logs := f.logText.String()
		if !strings.Contains(logs, "cause_type=worktree_nested_repository_in_ignored_output") || !strings.Contains(logs, "nested_git_path=") {
			t.Fatalf("keep was not explained: %s", logs)
		}
	})
}

// The normal case, with a live sibling: a clean terminal checkout is removed and
// logged, and the checkout of a run that is still running is left alone and
// logged as kept.
func TestSweepRemovesCleanTerminalAndLeavesRunningSibling(t *testing.T) {
	f := newCleanupFixture(t, "done-run", "completed", "active")
	sibling := filepath.Join(filepath.Dir(filepath.Dir(f.worktree.Path)), "live-run", "task-a1")
	wt, err := gitworktree.Create(context.Background(), f.store.log, f.base, sibling, "gormlin/live-run/task-a1")
	if err != nil {
		t.Fatal(err)
	}
	live := &runDoc{RunID: "live-run", State: "running", CreatedAt: now(), Isolation: "worktree", WorktreeBase: &f.base,
		Tasks: []*taskDoc{{ID: "task1", Key: "task", State: "running", Current: "attempt1", Attempts: []*attemptDoc{{ID: "attempt1", State: "running", Worktree: &worktreeDoc{Path: wt.Path, Branch: wt.Branch, State: "active"}}}}}}
	writeRun(t, f, live)
	if err = f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatalf("clean terminal checkout was not removed: %s", f.logText.String())
	}
	if _, err = os.Stat(wt.Path); err != nil {
		t.Fatalf("running run's checkout was touched: %v", err)
	}
	logs := f.logText.String()
	for _, want := range []string{"DAG terminal worktree removed", "run_id=done-run", "DAG startup kept worktrees of a run that is not finished", "run_id=live-run", "cause=run_not_terminal"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %q: %s", want, logs)
		}
	}
}

// writeRun stores a run document the way the fixtures' other runs are stored.
func writeRun(t *testing.T, f *cleanupFixture, run *runDoc) {
	t.Helper()
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	state := jobfiles.StateDone
	if run.State == "running" {
		state = jobfiles.StateRunning
	}
	if err = f.homes.Jobs.Write(jobfiles.Job{ID: string(run.RunID), Kind: kindDAG, State: state, CreatedAt: time.Now().UTC(), Body: body}); err != nil {
		t.Fatal(err)
	}
}
