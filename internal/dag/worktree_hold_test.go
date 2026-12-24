package dag

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A task that an older build held for its worktree was started again by itself
// after a restart. When that fails too it waits like any other, told once.
func TestAnOldWorktreeHoldThatFailsAgainIsHeldForARetry(t *testing.T) {
	f := newRetryFixture(t)
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		r.CallerOperationID = "submit"
		r.task("task").State, r.task("task").Reason = "held", reasonWorktreeAdd
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.holdReadyTask(f.run, "task", worktreeNotMade{seam.TypedError{Message: "disk full", UnderlyingCause: seam.UnderlyingCause{Type: reasonWorktreeAdd}}}); err != nil {
		t.Fatal(err)
	}
	run, err := f.state()
	if err != nil || len(run.HoldWakes) != 1 || !heldForWorktree(run.task("task")) {
		t.Fatalf("%v %+v", err, run.HoldWakes)
	}
	if ids, err := f.s.readyTaskIDs(f.run); err != nil || len(ids) != 0 {
		t.Fatalf("starts by itself: %v %v", ids, err)
	}
	if err = f.s.ParentNoticeLost(f.ctx, "item", seam.InboxDAGHold{RunID: "gone"}); err != nil {
		t.Fatalf("a run that is gone owes nothing: %v", err)
	}
}

// Closing Gormlin during the checkout is no failure of it: the next start
// makes the worktree again, and nobody is asked.
func TestAHostThatClosesDuringTheCheckoutHoldsNothing(t *testing.T) {
	hostgittest.Isolate(t, t.TempDir())
	f := newOfferFixture(t)
	r := newRetryFixture(t)
	f.git(f.repo, "config", "--global", "filter.slow.smudge", "sleep 60")
	f.git(f.repo, "config", "--global", "filter.slow.clean", "cat")
	for name, body := range map[string]string{".gitattributes": "slow.txt filter=slow\n", "slow.txt": "x\n"} {
		if err := os.WriteFile(filepath.Join(f.repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.git(f.repo, "add", ".gitattributes", "slow.txt")
	f.git(f.repo, "commit", "-q", "-m", "slow")
	base, _, err := gitworktree.Inspect(f.ctx, r.s.log, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.s.mutate(r.run, func(run *runDoc) error {
		run.CallerOperationID, run.Isolation, run.WorktreeBase = "submit", "worktree", &base
		run.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.repo}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, closeHost := context.WithCancel(r.ctx)
	time.AfterFunc(2*time.Second, closeHost)
	if n, err := r.s.Advance(ctx, r.run, 2); n != 0 || err == nil {
		t.Fatalf("admitted %d, %v", n, err)
	}
	run, err := r.state()
	if err != nil || run.task("task").State != "ready" || run.task("task").WorktreeHold != nil || len(run.HoldWakes) != 0 {
		t.Fatalf("after closing: %v %+v", err, run.task("task"))
	}
	f.git(f.repo, "config", "--global", "filter.slow.smudge", "cat")
	if n, err := r.s.Advance(r.ctx, r.run, 2); n != 1 || err != nil {
		t.Fatalf("the next start admitted %d: %v", n, err)
	}
}
