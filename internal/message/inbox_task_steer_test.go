package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakeSteerStore answers a steer of one running operation.
type fakeSteerStore struct {
	op             *opState
	task           bool
	refuse         error // SteerAllowed's answer
	submitErr      error
	withdrawErr    error
	asked          bool
	cancelledFirst bool
}

func (s *fakeSteerStore) SteerAllowed(context.Context, seam.LiveControlActor, seam.OpaqueID) error {
	return s.refuse
}
func (s *fakeSteerStore) TaskSteerTarget(_ context.Context, req seam.LiveControlBegin) (seam.OpaqueID, bool, error) {
	return req.Target.OperationID, s.task, nil
}
func (s *fakeSteerStore) SubmitInboxControl(context.Context, seam.LiveControlBegin) (seam.InboxControlSubmission, error) {
	s.asked, s.cancelledFirst = true, s.op.cancelRequested
	return seam.InboxControlSubmission{}, s.submitErr
}
func (s *fakeSteerStore) KeepForNextTurn(seam.OpaqueID) bool { return true }
func (s *fakeSteerStore) WithdrawTaskHold(context.Context, seam.LiveControlCommand) (*seam.WithdrawnHold, error) {
	return nil, s.withdrawErr
}
func (s *fakeSteerStore) NoteSteer(_ seam.OpaqueID, disposition string, moved []seam.OpaqueID, _ *seam.WithdrawnHold) (seam.LiveControlCommand, error) {
	return seam.LiveControlCommand{Result: &seam.LiveControlResult{Disposition: disposition, MovedJobIDs: moved}}, nil
}

func steerFixture(task bool) (*Authority, *fakeSteerStore, seam.LiveControlBegin) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	op := &opState{operationID: "op", dispatchStarted: true, hostCalls: 1, cancelFunc: func() {}}
	a.inFlight["op"] = op
	return a, &fakeSteerStore{op: op, task: task}, seam.LiveControlBegin{CommandID: "steer-1", Action: seam.LiveControlSteer, Text: "stop and do this instead",
		Target: seam.LiveControlTarget{OperationID: "op"}, Actor: seam.LiveControlActor{PrincipalID: "p", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "p"}}}
}

// A turn is cut only once the steer's text is queued, so a text that cannot be
// queued, that no turn will read, or whose sender may not steer, cuts nothing.
func TestSteerQueuesBeforeItCuts(t *testing.T) {
	for name, c := range map[string]struct {
		task                    bool
		refuse, queue, withdraw error
		cut                     bool
	}{
		"worker":         {task: true, cut: true},
		"other agent":    {cut: true},
		"not queued":     {task: true, queue: errors.New("the queue cannot be written")},
		"task ended now": {task: true, withdraw: errors.New("the attempt is over")},
		"may not steer":  {refuse: errors.New("not a worker")},
	} {
		t.Run(name, func(t *testing.T) {
			a, store, req := steerFixture(c.task)
			store.refuse, store.submitErr, store.withdrawErr = c.refuse, c.queue, c.withdraw
			got, err := a.controlInboxSteer(context.Background(), store, req)
			if store.cancelledFirst || store.asked == (c.refuse != nil) {
				t.Fatalf("cut before the text was queued: %v, queued: %v", store.cancelledFirst, store.asked)
			}
			if store.op.cancelRequested != c.cut || (err == nil) != c.cut || c.cut && got.Result.Disposition != seam.LiveDispositionCut {
				t.Fatalf("cut %v, result %+v, err %v", store.op.cancelRequested, got.Result, err)
			}
		})
	}
}

// A steer only ends the turn; a stop, before or after it, ends the work.
func TestAStopTakesThePlaceOfASteer(t *testing.T) {
	kind := func(op *opState) string { return op.cancellationCause.underlying().Type }
	stop := seam.WithCancelActor(context.Background(), seam.CancelActorOperator, "test")
	a, store, _ := steerFixture(true)
	op := store.op
	if _, err := a.CancelWithCause(context.Background(), op.operationID, cancellationCauseSteer); err != nil || kind(op) != seam.CauseInterruptedBySteer {
		t.Fatalf("after the steer: %q %v", kind(op), err)
	}
	if _, err := a.Cancel(stop, op.operationID); err != nil || op.cancellationCause != CancellationCauseOperatorStop {
		t.Fatalf("after the stop: %q %v", op.cancellationCause, err)
	}
	steered := cancellationCauseSteer.underlying()
	if got := a.stopAfterSteer(op, &steered); got.Type != "operation_cancelled" {
		t.Fatalf("the turn's recorded cause = %+v", got)
	}

	a, store, req := steerFixture(true)
	if _, err := a.Cancel(stop, "op"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.controlInboxSteer(context.Background(), store, req); err == nil || store.asked || store.op.cancellationCause != CancellationCauseOperatorStop {
		t.Fatalf("a steer after the stop: err %v, queued %v, cause %q", err, store.asked, store.op.cancellationCause)
	}
}
