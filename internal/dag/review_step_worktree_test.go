package dag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// orderedAttempt is a run whose reviewer rejected "task", so its next attempt
// is ordered, in a repository whose checkout fails until allow is called.
func orderedAttempt(t *testing.T) (f *retryFixture, allow func()) {
	t.Helper()
	hostgittest.Isolate(t, t.TempDir())
	g := newOfferFixture(t)
	f = newRetryFixture(t)
	g.git(g.repo, "config", "--global", "filter.fail.smudge", "false")
	g.git(g.repo, "config", "--global", "filter.fail.clean", "cat")
	g.git(g.repo, "config", "--global", "filter.fail.required", "true")
	for name, body := range map[string]string{".gitattributes": "f.txt filter=fail\n", "f.txt": "x\n"} {
		if err := os.WriteFile(filepath.Join(g.repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g.git(g.repo, "add", ".gitattributes", "f.txt")
	g.git(g.repo, "commit", "-q", "-m", "fails")
	base, _, err := gitworktree.Inspect(f.ctx, f.s.log, g.repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.conversations.SelectAgentRoute(f.ctx, seam.SelectAgentRouteCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint},
		StandingAgentID: f.parent.StandingAgentID, ConversationID: f.parent.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.mutate(f.run, func(r *runDoc) error {
		r.CallerOperationID, r.Isolation, r.WorktreeBase = "submit", "worktree", &base
		r.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: g.repo}}
		done := func(id seam.OpaqueID) *attemptDoc {
			return &attemptDoc{ID: id, Ordinal: 1, State: "completed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now(),
				Results: []resultDoc{{ResultID: id + "-result", Outcome: string(seam.OutcomeCompleted)}}}
		}
		work, review := r.task("task"), done("review-1")
		work.State, work.Reason, work.Current, work.Attempts = "pending", reasonEscalating, "work-1", []*attemptDoc{done("work-1")}
		work.Pending = &pendingEscalation{Reasons: "needs evidence", ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-1", Pinned: true}
		review.Verdict = &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs evidence", Outcome: seam.DAGVerdictEscalating, ReviewedTaskID: "task", ReviewedAttemptID: "work-1"}
		r.Tasks = append(r.Tasks, &taskDoc{ID: "reviewer", Key: "reviewer", Spec: seam.DAGTaskSpec{Key: "reviewer", Title: "reviewer", StandingAgentID: seam.StandingAgentID, Instructions: "review", Reviews: "task"},
			Binding: work.Binding, State: "pending", Reason: reasonEscalating, Current: "review-1", Attempts: []*attemptDoc{review}})
		r.Edges = []edgeDoc{{Parent: "task", Child: "reviewer"}, {Parent: "reviewer", Child: "after"}}
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f, func() { g.git(g.repo, "config", "--global", "filter.fail.smudge", "cat") }
}

func (f *retryFixture) pass(times int) *runDoc {
	f.t.Helper()
	for range times {
		if err := f.s.Reconcile(f.ctx, f.run); err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.s.Advance(f.ctx, f.run, 2); err != nil && refusalCause(err) != reasonWorktreeAdd {
			f.t.Fatal(err)
		}
	}
	run, err := f.state()
	if err != nil {
		f.t.Fatal(err)
	}
	return run
}

func (f *retryFixture) checkouts() int {
	return strings.Count(f.logs.String(), "git worktree add failed")
}

func (f *retryFixture) plainRetry() {
	f.t.Helper()
	if out, err := f.s.QueuePlainRetry(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"}); err != nil || out.Disposition != reasonRetryQueued {
		f.t.Fatalf("retry: %+v %v", out, err)
	}
}

func TestAnOrderedAttemptWithoutAWorktreeIsHeldForARetry(t *testing.T) {
	f, allow := orderedAttempt(t)
	run := f.pass(3)
	if task := run.task("task"); f.checkouts() != 1 || !heldForWorktree(task) || task.Reason != reasonWorktreeAdd || task.Pending == nil || len(task.Attempts) != 1 || run.State != "held" {
		t.Fatalf("%d checkouts by itself, run %s, task %+v", f.checkouts(), run.State, task)
	}
	items := f.notices()
	if len(items) != 1 || items[0].DAGHold == nil || items[0].DAGHold.Kind != seam.DAGNoticeWorktree || !strings.Contains(items[0].Content.Blocks[0].Text, "the attempt the review ordered never started") {
		t.Fatalf("notices: %+v", items)
	}
	view, err := f.s.QueryDAG(f.ctx, seam.DAGQuery{Endpoint: f.endpoint, RunID: f.run})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range view.Run.Tasks {
		if task.WorktreeHeld != (task.TaskID == "task") {
			t.Errorf("%s: worktree_held %t", task.TaskID, task.WorktreeHeld)
		}
	}
	// The old attempt's own result, read again without its child, does not end the hold.
	if err = f.s.mutate(f.run, func(r *runDoc) error { r.task("task").Attempts[0].WorkOriginID = "gone"; return nil }); err != nil {
		t.Fatal(err)
	}
	if run = f.pass(1); !heldForWorktree(run.task("task")) {
		t.Fatalf("the hold ended by itself: %+v", run.task("task"))
	}
	if err = f.s.mutate(f.run, func(r *runDoc) error { r.task("task").Attempts[0].WorkOriginID = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	f.plainRetry()
	if run = f.pass(2); f.checkouts() != 2 || len(run.HoldWakes) != 1 || run.HoldWakes[0].Meta.Generation != 2 {
		t.Fatalf("a second failure: %d checkouts, notices %+v", f.checkouts(), run.HoldWakes)
	}
	allow()
	f.plainRetry()
	run = f.pass(1)
	if task := run.task("task"); len(task.Attempts) != 2 || task.Attempts[1].Escalation == nil || task.Attempts[1].Worktree == nil || task.Pending != nil || len(run.HoldWakes) != 0 {
		t.Fatalf("after the retry: %+v", task)
	}
}

func TestAnOrderedAttemptWithoutAWorktreeIsCancelled(t *testing.T) {
	f, _ := orderedAttempt(t)
	f.pass(1)
	decision, live, err := f.s.PrepareStop(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "cancel", Action: seam.DAGActionCancel, RunID: f.run, TaskID: "task"})
	if err != nil || len(live) != 0 {
		t.Fatalf("%v %v", live, err)
	}
	if out, err := f.s.RecordStop(f.ctx, decision); err != nil || out.Disposition != "cancelled" {
		t.Fatalf("cancel: %+v %v", out, err)
	}
	run := f.pass(2)
	if run.task("task").State != "cancelled" || run.task("reviewer").State != "cancelled" || len(run.HoldWakes) != 0 || f.checkouts() != 1 {
		t.Fatalf("task %s, reviewer %s, notices %d, %d checkouts", run.task("task").State, run.task("reviewer").State, len(run.HoldWakes), f.checkouts())
	}
}

// After a Stop the task is no longer held for its worktree, so once the run is
// reopened another refusal of its start passes by itself.
func TestAStopEndsTheWorktreeHold(t *testing.T) {
	for _, savedByOlderBuild := range []bool{false, true} {
		f := newRetryFixture(t)
		if err := f.s.holdReadyTask(f.run, "task", worktreeNotMade{seam.TypedError{Message: "disk full", UnderlyingCause: seam.UnderlyingCause{Type: reasonWorktreeAdd}}}); err != nil {
			t.Fatal(err)
		}
		if out, err := f.s.stopRun(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "stop", RunID: f.run}); err != nil || out.Disposition != "stop_requested" {
			t.Fatalf("stop: %+v %v", out, err)
		}
		if err := f.s.mutate(f.run, func(r *runDoc) error {
			hold := r.task("task").WorktreeHold
			if hold.Held {
				t.Error("the hold outlived the Stop")
			}
			hold.Held = savedByOlderBuild
			reopenStoppedRun(r, &runReopen{}, "another")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := f.s.holdReadyTask(f.run, "task", seam.TypedError{UnderlyingCause: seam.UnderlyingCause{Type: "route_busy"}}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond)
		if ids, err := f.s.readyTaskIDs(f.run); err != nil || len(ids) != 1 || ids[0] != "task" {
			t.Errorf("older build %t: started again: %v %v", savedByOlderBuild, ids, err)
		}
	}
}
