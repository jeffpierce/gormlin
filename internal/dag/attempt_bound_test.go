package dag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// boundRun is heldReviewRun with the reviewed task "t1" (key work) at the attempt limit.
// stuck puts it back in the state a retry_at left it in on run 6d436999: pending with a
// reviewer order that admission refuses (gormlin_bugs:517).
func boundRun(t *testing.T, stuck bool) (*Store, *runDoc, seam.SurfaceEndpoint, *strings.Builder) {
	t.Helper()
	s, run, endpoint, logs := heldReviewRun(t)
	err := s.mutateRun(run.RunID, true, func(r *runDoc) error {
		x := r.task("t1")
		for len(x.Attempts) < maxAttempts {
			x.Attempts = append(x.Attempts, &attemptDoc{ID: seam.NewOpaqueID(), State: "completed", ConfigRevision: 1, CreatedAt: now()})
		}
		if stuck {
			x.State, x.Reason = "pending", reasonEscalating
			x.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt", MinLevel: 1, Pinned: true}
			rv := r.task("reviewer")
			rv.State, rv.Reason = "pending", reasonEscalating
			rv.Attempts[0].Verdict.Outcome = seam.DAGVerdictEscalating
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, run, endpoint, logs
}

func typedCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return ""
}

func holdOf(t *testing.T, s *Store, runID seam.OpaqueID) (*seam.DAGReviewHold, string) {
	t.Helper()
	var hold *seam.DAGReviewHold
	var state string
	if err := s.read(runID, func(saved *runDoc) error {
		snap, err := s.snapshotRun(context.Background(), saved)
		if err != nil {
			return err
		}
		for _, task := range snap.Tasks {
			if task.TaskID == "t1" {
				hold, state = task.ReviewHold, string(task.State)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return hold, state
}

// retry_at and retry on a task at the limit refuse up front, and its hold offers no retry.
func TestRetryAtAndRetryRefuseAtAttemptBound(t *testing.T) {
	ctx := context.Background()
	s, run, endpoint, logs := boundRun(t, false)
	hold, state := holdOf(t, s, run.RunID)
	if state != "held" || hold == nil || len(hold.RetryChoices) != 0 || len(hold.Actions) != 2 || !strings.Contains(hold.Summary, "no further attempt can start") {
		t.Fatalf("hold at the limit must offer accept_anyway and cancel_task only: state=%s %+v", state, hold)
	}
	for _, cmd := range []seam.DAGTaskCommand{
		{Action: seam.DAGActionRetryAt, RetryChoice: "member:0"},
		{Action: seam.DAGActionRetryAt, RetryChoice: "pinned"},
	} {
		cmd.Endpoint, cmd.CommandID, cmd.RunID, cmd.TaskID, cmd.ExpectedAttemptID = endpoint, seam.OpaqueID("cmd-"+string(cmd.Action)+cmd.RetryChoice), run.RunID, "t1", "work-attempt"
		out, err := s.ControlDAG(ctx, cmd)
		if typedCause(err) != causeAttemptBound || !strings.Contains(err.Error(), "accept_anyway") {
			t.Fatalf("%s %s: want a plain %s refusal naming accept_anyway, got disposition=%q err=%v", cmd.Action, cmd.RetryChoice, causeAttemptBound, out.Disposition, err)
		}
	}
	if _, state = holdOf(t, s, run.RunID); state != "held" {
		t.Fatalf("a refused retry changed the task to %s", state)
	}
	if !strings.Contains(logs.String(), "DAG retry refused at the attempt limit") {
		t.Fatalf("no receipt for the refusal:\n%s", logs)
	}
	// The way out the refusal names works.
	if _, err := s.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "accept", RunID: run.RunID, TaskID: "t1", ExpectedAttemptID: "work-attempt", Action: seam.DAGActionAcceptAnyway}); err != nil {
		t.Fatalf("accept_anyway at the limit: %v", err)
	}
	if _, state = holdOf(t, s, run.RunID); state != "completed" {
		t.Fatalf("accept_anyway left the task %s", state)
	}
}

// A plain dag retry of a failed task at the limit says why, instead of queueing an attempt
// admission refuses.
func TestPlainRetryRefusesAtAttemptBound(t *testing.T) {
	f := newRetryFixture(t)
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		for i := 1; i <= maxAttempts; i++ {
			task.Attempts = append(task.Attempts, &attemptDoc{ID: seam.NewOpaqueID(), Ordinal: i, State: "failed", ConfigRevision: f.auth.Current().Revision, CreatedAt: now()})
		}
		task.Current, task.State = task.Attempts[maxAttempts-1].ID, "failed"
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err := f.s.QueuePlainRetry(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"})
	requireQueueCause(t, err, causeAttemptBound)
	if err == nil || !strings.Contains(err.Error(), "cancel_task") {
		t.Fatalf("the refusal must say what the operator can do: %v", err)
	}
	run, _, rerr := f.s.exactRun(f.run)
	if rerr != nil || run.task("task").QueuedRetry != nil {
		t.Fatalf("a refused retry queued something: %v", rerr)
	}
}

// A task already stuck pending at the limit (an order admission refuses) is held once, with
// cause attempt_bound and one ERROR (that state is a break), and the advance pass then stops retrying it.
func TestStuckEscalationAtAttemptBoundIsHeldWithOneError(t *testing.T) {
	ctx := context.Background()
	s, run, _, logs := boundRun(t, true)
	if err := s.advanceReviews(ctx, nil, run.RunID); err != nil {
		t.Fatalf("advance: %v", err)
	}
	hold, state := holdOf(t, s, run.RunID)
	if state != "held" || hold == nil || hold.Cause != causeAttemptBound || len(hold.RetryChoices) != 0 {
		t.Fatalf("stuck task must show held with cause attempt_bound and no retry: state=%s %+v", state, hold)
	}
	warns := func() int {
		n := 0
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.Contains(line, "level=ERROR") && strings.Contains(line, causeAttemptBound) {
				n++
			}
		}
		return n
	}
	if warns() != 1 {
		t.Fatalf("want exactly one ERROR naming %s, got %d:\n%s", causeAttemptBound, warns(), logs)
	}
	before := logs.Len()
	if err := s.advanceReviews(ctx, nil, run.RunID); err != nil {
		t.Fatalf("second advance: %v", err)
	}
	if strings.Contains(logs.String()[before:], "dag.review.step") || warns() != 1 {
		t.Fatalf("the held task was tried again:\n%s", logs.String()[before:])
	}
}

// A reviewer's rejection of an eighth attempt holds at once instead of ordering a ninth.
func TestRejectionAtAttemptBoundHoldsInsteadOfEscalating(t *testing.T) {
	s, run, _, _ := heldReviewRun(t)
	err := s.mutateRun(run.RunID, true, func(r *runDoc) error {
		x, rv := r.task("t1"), r.task("reviewer")
		for len(x.Attempts) < maxAttempts {
			x.Attempts = append(x.Attempts, &attemptDoc{ID: seam.NewOpaqueID(), State: "completed", ConfigRevision: 1, CreatedAt: now()})
		}
		x.Current = x.Attempts[len(x.Attempts)-1].ID
		x.Attempts[len(x.Attempts)-1].Level = x.Attempts[0].Level
		x.State, x.Reason, x.Pending = "completed", "", nil
		rv.State, rv.Reason = "completed", ""
		rv.Attempts[0].State = "completed"
		rv.Attempts[0].Verdict.ReviewedAttemptID, rv.Attempts[0].Verdict.Outcome = x.Current, ""
		rec := &transitions{}
		s.settleVerdicts(rec, r)
		if x.State != "held" || !strings.HasPrefix(x.Reason, causeAttemptBound) {
			t.Fatalf("rejection at the limit: task %s/%q, want held/%s", x.State, x.Reason, causeAttemptBound)
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
}
