package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobsRetryUsesFailedOrCancelledSuccessor(t *testing.T) {
	for _, outcome := range []seam.Outcome{seam.OutcomeFailed, seam.OutcomeCancelled} {
		t.Run(string(outcome), func(t *testing.T) {
			ctx := context.Background()
			f := newRetryDAGFixture(t)
			first := f.first(t)
			next := f.successor(t, first)
			f.refuseRetry(t, "retry_source") // Successor is still active.
			next.finish(t, next.first, outcome, "")
			next.capture(t, next.first)
			if err := f.d.Reconcile(ctx, f.run); err != nil {
				t.Fatal(err)
			}
			cmd := f.retryCommand()
			retried, err := f.d.ControlDAG(ctx, cmd)
			if err != nil {
				t.Fatalf("settled sequence2 retry: %v", err)
			}
			view := f.view(t, f.run)
			if len(view.Tasks[0].Attempts) != 2 || view.Tasks[0].CurrentAttemptID != retried.AttemptID ||
				view.Tasks[0].Attempts[1].WorkOriginID == f.attempt.WorkOriginID || view.Tasks[0].Attempts[1].Child.ConversationID == f.attempt.Child.ConversationID {
				t.Fatal("retry did not admit one distinct child/attempt")
			}
			if replay, err := f.d.ControlDAG(ctx, cmd); err != nil || !replay.Replayed || replay.AttemptID != retried.AttemptID {
				t.Fatalf("exact retry replay changed attempt: %+v %v", replay, err)
			}
			old, err := f.c.ReadWorkInvocation(ctx, f.p, f.attempt.WorkOriginID)
			if err != nil || old.Accepted.OperationID != first.first.OperationID || old.Result == nil || old.Result.Outcome != seam.OutcomeCompleted {
				t.Fatalf("original historical receipt changed: %+v %v", old, err)
			}
		})
	}
}

func TestJobsRetryRequiresSettledStopForHandoffGap(t *testing.T) {
	ctx := context.Background()
	f := newRetryDAGFixture(t)
	first := f.first(t)
	r := first.handoff(t)
	first.capture(t, first.first)
	f.refuseRetry(t, "retry_source") // Handoff closeout alone is not work failure.
	f.captureStop(t, true)
	retried, err := f.d.ControlDAG(ctx, f.retryCommand())
	if err != nil || retried.Disposition != "retried" {
		t.Fatalf("settled cancelled handoff gap: %+v %v", retried, err)
	}
	w, err := f.c.NewWorkDispatch(f.p, f.endpoint, seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: f.attempt.WorkOriginID, ProducerRevision: 1,
		Target: *r.Successor, ExpectedConfigRevision: 1, Sequence: 2, PreviousOperationID: first.first.OperationID, RolloverCommandID: r.CommandID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = w.Prepare(ctx); err == nil {
		t.Fatal("retry removed original origin continuation fence")
	}
}

func TestJobsRetryNeverAdmittedStopNeedsNoProviderResult(t *testing.T) {
	f := newRetryDAGFixture(t)
	f.captureStop(t, false)
	if _, err := f.d.ControlDAG(context.Background(), f.retryCommand()); err != nil {
		t.Fatalf("never-admitted retry acquired a provider-result prerequisite: %v", err)
	}
}

func TestJobsRetryCannotCrossWholeRunStop(t *testing.T) {
	ctx := context.Background()
	f := newRetryDAGFixture(t)
	next := f.successor(t, f.first(t))
	if err := f.d.Reconcile(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	view := f.view(t, f.run)
	if _, err := f.d.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: "stop_run", RunID: f.run, ExpectedRunRevision: view.Revision}); err != nil {
		t.Fatal(err)
	}
	next.finish(t, next.first, seam.OutcomeCancelled, "")
	next.capture(t, next.first)
	if err := f.d.Reconcile(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	f.refuseRetry(t, "run_stop_requested")
}

func TestJobsRetryStopIntentDoesNotSettleActiveSuccessor(t *testing.T) {
	f := newRetryDAGFixture(t)
	f.successor(t, f.first(t))
	f.captureStop(t, true)
	f.refuseRetry(t, "retry_active")
}
