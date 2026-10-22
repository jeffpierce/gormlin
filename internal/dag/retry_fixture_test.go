package dag

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type retryDAGFixture struct {
	*workspaceDAGFixture
	run     seam.OpaqueID
	task    seam.OpaqueID
	attempt seam.DAGAttemptSnapshot
	p       *conversation.WorkProducer
}

func newRetryDAGFixture(t *testing.T) *retryDAGFixture {
	t.Helper()
	ctx := context.Background()
	f := newWorkspaceDAGFixture(t)
	cmd := f.command(t)
	cmd.Definition.Tasks = cmd.Definition.Tasks[:1]
	created, err := f.d.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := f.d.Advance(ctx, created.RunID, 1); err != nil || count != 1 {
		t.Fatalf("initial admission: %d %v", count, err)
	}
	view := f.view(t, created.RunID)
	p, _, err := f.d.OpenWorkProducer(ctx, ctx, created.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return &retryDAGFixture{workspaceDAGFixture: f, run: created.RunID, task: view.Tasks[0].TaskID, attempt: view.Tasks[0].Attempts[0], p: p}
}

func (f *retryDAGFixture) first(t *testing.T) *chainFixture {
	t.Helper()
	return f.accept(t, f.p, f.attempt, f.attempt.Child, 1, "", "")
}

func (f *retryDAGFixture) successor(t *testing.T, first *chainFixture) *chainFixture {
	t.Helper()
	r := first.handoff(t)
	first.capture(t, first.first) // Preserve the historical completed closeout too.
	return f.accept(t, f.p, f.attempt, *r.Successor, 2, first.first.OperationID, r.CommandID)
}

func (f *retryDAGFixture) retryCommand() seam.DAGTaskCommand {
	return seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: "retry", RunID: f.run, TaskID: f.task, ExpectedAttemptID: f.attempt.AttemptID}
}

func (f *retryDAGFixture) refuseRetry(t *testing.T, cause string) {
	t.Helper()
	before := len(f.view(t, f.run).Tasks[0].Attempts)
	_, err := f.d.ControlDAG(context.Background(), f.retryCommand())
	var typed seam.TypedError
	if !errors.As(err, &typed) || (cause != "" && typed.UnderlyingCause.Type != cause) {
		t.Fatalf("retry should refuse %q: %v", cause, err)
	}
	view := f.view(t, f.run)
	if len(view.Tasks[0].Attempts) != before || view.Tasks[0].CurrentAttemptID != f.attempt.AttemptID {
		t.Fatal("refused retry changed attempt identity")
	}
}

func (f *retryDAGFixture) captureStop(t *testing.T, gap bool) seam.ChildResultObservation {
	t.Helper()
	ctx := context.Background()
	var source seam.ChildResultSource
	if gap {
		reply, err := f.c.StopChildWork(ctx, f.p, seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.attempt.WorkOriginID})
		if err != nil || reply.WorkStop == nil {
			t.Fatalf("origin stop: %+v %v", reply, err)
		}
		source = seam.ChildResultSource{Kind: "operator_work_stop", OperationID: reply.WorkStop.LatestOperationID, ReceiptID: reply.WorkStop.StopID}
	} else {
		reply, err := f.c.StopUnadmittedChild(ctx, f.p, seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.attempt.WorkOriginID})
		if err != nil || reply.Stop == nil {
			t.Fatalf("unadmitted stop: %+v %v", reply, err)
		}
		source = seam.ChildResultSource{Kind: "unadmitted_stop", OperationID: reply.Stop.OperationID, ReceiptID: reply.Stop.ReceiptID}
	}
	obs, err := f.c.CaptureChildResult(ctx, f.p, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.attempt.WorkOriginID, Source: source})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.d.Reconcile(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	return obs
}
