package dag

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestIndependent398DiscardedRetry(t *testing.T) {
	p := newReviewProbe(t, true)
	p.advance()
	first := p.attempt("task", 1)
	if got := p.git.git(first.Worktree.Path, "rev-parse", "HEAD"); got != p.base {
		t.Fatalf("first HEAD=%s base=%s", got, p.base)
	}
	tip := p.commit(first, "builder.txt")
	p.finish("task", first, "", "")
	p.review(1, "include a boundary case")
	cmd := p.command(seam.DAGActionRetryAt, "task", "first-ruling", "pinned", "keep the committed builder change")
	firstReceipt := p.control(cmd)
	p.advance()
	second := p.attempt("task", 2)
	if second.Worktree.StartCommit != tip || second.Worktree.PreviousTip != tip {
		t.Fatalf("second start=%+v want %s", second.Worktree, tip)
	}
	builder := p.input(second)
	for _, want := range []string{"Orchestrator ruling on this review (ruled by operator at ", cmd.Reason, "include a boundary case"} {
		if strings.Count(builder, want) != 1 {
			t.Errorf("builder dispatch input must contain %q once: %q", want, builder)
		}
	}
	if replay := p.control(cmd); replay.ReceiptID != firstReceipt.ReceiptID {
		t.Errorf("retry_at replay receipt changed: %s -> %s", firstReceipt.ReceiptID, replay.ReceiptID)
	}
	p.finish("task", second, "", "")
	second = p.attempt("task", 2)
	if ref := p.git.git(p.git.repo, "branch", "--list", second.Worktree.Branch); ref != "" || second.Worktree.State != "empty" {
		t.Fatalf("expected real offer to discard unmodified second worktree; state=%s branch=%q", second.Worktree.State, ref)
	}
	p.advance()
	reviewer := p.attempt("inspect", 2)
	reviewerInput := p.input(reviewer)
	for _, want := range []string{"Prior verdict for this re-review: reject", "include a boundary case", "Orchestrator ruling on the previous review", cmd.Reason} {
		if strings.Count(reviewerInput, want) != 1 {
			t.Errorf("reviewer dispatch input must contain %q once: %q", want, reviewerInput)
		}
	}
	p.finish("inspect", reviewer, "reject", "check one more case")
	p.control(p.command(seam.DAGActionRetryAt, "task", "second-ruling", "pinned", "keep the previous commit through cleanup"))
	p.advance()
	third := p.attempt("task", 3)
	input3 := p.input(third)
	if strings.Contains(input3, cmd.Reason) || !strings.Contains(input3, "check one more case") {
		t.Errorf("third dispatch input leaked stale ruling or lost fresh verdict: %q", input3)
	}
	run, err := p.state()
	if err != nil {
		t.Fatal(err)
	}
	wantSize := "ruling_bytes=" + strconv.Itoa(len(cmd.Reason))
	var found bool
	for _, row := range run.Logs {
		if row.Event != "operator_retry" || row.AttemptID != string(first.ID) {
			continue
		}
		found = true
		if strings.Contains(row.Reason, cmd.Reason) || !strings.Contains(row.Reason, wantSize) {
			t.Errorf("retry log should keep %s, got %q", wantSize, row.Reason)
		}
	}
	if !found || strings.Contains(p.logs.String(), cmd.Reason) {
		t.Errorf("missing retry log or raw ruling leaked to diagnostic log")
	}
	actual := p.git.git(third.Worktree.Path, "rev-parse", "HEAD")
	t.Logf("base=%s first_tip=%s retry2_branch=%s retry2_status=%s retry3_HEAD=%s previous_tip=%q choice=%s", p.base, tip, second.Worktree.Branch, second.Worktree.State, actual, third.Worktree.PreviousTip, third.Worktree.StartChoice)
	if actual != tip || third.Worktree.PreviousTip != tip || third.Worktree.StartChoice != "previous_tip" {
		t.Fatalf("third retry lost committed attempt-1 work after normal empty attempt-2 cleanup")
	}
}

func TestIndependent398NoteAndAutomaticReview(t *testing.T) {
	p := newReviewProbe(t, true)
	if got := tools.ActionClass("dag", "task_note"); got != tools.ActionExternal {
		t.Errorf("task_note classification=%s", got)
	}
	run, err := p.state()
	if err != nil {
		t.Fatal(err)
	}
	member := run.task("task").Binding.RouteModel.RouteModelIntent
	pool := routing.Pool{ID: "verify-ladder", Name: "Verify ladder", Members: []routing.Member{
		{Route: member, Level: routing.LevelPtr(0)}, {Route: member, Level: routing.LevelPtr(1)}, {Route: member, Level: routing.LevelPtr(2)},
	}}
	if err := p.s.mutate(p.run, func(r *runDoc) error {
		r.task("task").Binding = dagSelection{RouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: pool.ID}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	note := p.command(seam.DAGActionTaskNote, "inspect", "waiting-note", "", "pending reviewer note")
	receipt := p.control(note)
	late := p.command(seam.DAGActionTaskNote, "task", "planning-note", "", "late planning note")
	var checked bool
	p.s.BindRoutePools(reenterAdmissionPool{pool: pool, call: func(ctx context.Context) {
		if checked {
			return
		}
		checked = true
		if out, err := p.s.ControlDAG(ctx, late); !taskAdmissionBusy(err) {
			p.t.Errorf("planning should refuse the note without acknowledging it: %+v, %v", out, err)
		}
	}})
	p.advance()
	if !checked {
		t.Fatal("did not enter actual pool planning")
	}
	first := p.attempt("task", 1)
	if input := p.input(first); strings.Contains(input, late.Reason) {
		t.Errorf("unexpected refusal text reached dispatch: %q", input)
	}
	if run, err := p.state(); err != nil || run.task("task").PendingNote != nil {
		t.Fatalf("planning note remained pending or unreadable: %v", err)
	}
	if again := p.control(note); again.ReceiptID != receipt.ReceiptID {
		t.Errorf("pending note replay changed receipt")
	}
	if err := p.s.Reconcile(p.ctx, p.run); err != nil {
		t.Fatal(err)
	}
	running := p.command(seam.DAGActionTaskNote, "task", "running-note", "", "must use steer")
	if _, err := p.s.ControlDAG(p.ctx, running); refusalCause(err) != "task_note_running" || !strings.Contains(fmt.Sprint(err), "jobs worker_steer") || !strings.Contains(fmt.Sprint(err), string(p.sends[first.ID].accepted.OperationID)) {
		t.Errorf("running task note: %v", err)
	}
	p.commit(first, "auto.txt")
	p.finish("task", first, "", "")
	p.advance()
	reviewer := p.attempt("inspect", 1)
	if input := p.input(reviewer); strings.Count(input, note.Reason) != 1 || !strings.Contains(input, "Orchestrator note (added by operator at ") {
		t.Errorf("pending note dispatch: %q", input)
	}
	p.finish("inspect", reviewer, "reject", "automatic rejection one")
	p.advance()
	second := p.attempt("task", 2)
	if second.Level == nil || *second.Level != 1 || !strings.Contains(p.input(second), "automatic rejection one") {
		t.Errorf("ladder step or reasons missing: %+v", second.Level)
	}
	p.commit(second, "auto2.txt")
	p.finish("task", second, "", "")
	p.advance()
	rereview := p.attempt("inspect", 2)
	if input := p.input(rereview); !strings.Contains(input, "Prior verdict for this re-review: reject\nReviewer reasons:\nautomatic rejection one") || strings.Contains(input, note.Reason) {
		t.Errorf("automatic re-review dispatch lost verdict or redelivered note: %q", input)
	}
	p.finish("inspect", rereview, "reject", "automatic rejection two")
	p.advance()
	third := p.attempt("task", 3)
	if third.Level == nil || *third.Level != 2 {
		t.Fatalf("second escalation missing: %+v", third.Level)
	}
	p.commit(third, "auto3.txt")
	p.finish("task", third, "", "")
	p.review(3, "ladder exhausted")
	run, err = p.state()
	if err != nil || !strings.HasPrefix(run.task("task").Reason, "review_rejected_exhausted") {
		t.Fatalf("expected two-step bound: %+v, %v", run.task("task"), err)
	}
	p.control(p.command(seam.DAGActionCancelTask, "task", "cancel-held", "", "cancel decision marker"))
	run, err = p.state()
	if err != nil || run.task("task").State != "cancelled" || run.task("inspect").State != "cancelled" || run.task("after").State != "cancelled" {
		t.Fatalf("cancel did not cascade: %+v, %v", run, err)
	}
}
