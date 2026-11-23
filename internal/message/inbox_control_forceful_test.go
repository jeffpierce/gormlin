package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// forcefulStore records whether the operation was already cancelled when the
// steer's text reached the queue write.
type forcefulStore struct {
	allowed        bool
	op             *opState
	cancelledFirst bool
	submitErr      error
}

func (s *forcefulStore) InterruptAllowed(context.Context, seam.LiveControlActor, seam.OpaqueID) (bool, error) {
	return s.allowed, nil
}
func (s *forcefulStore) SubmitInboxControl(context.Context, seam.LiveControlBegin) (seam.InboxControlSubmission, error) {
	s.cancelledFirst = s.op.cancelRequested
	return seam.InboxControlSubmission{Interrupt: s.allowed}, s.submitErr
}

func forcefulFixture(allowed bool) (*Authority, *forcefulStore, *opState) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	op := &opState{operationID: "op", dispatchStarted: true, cancelFunc: func() {}}
	a.inFlight["op"] = op
	return a, &forcefulStore{allowed: allowed, op: op}, op
}

func forcefulRequest() seam.LiveControlBegin {
	return seam.LiveControlBegin{CommandID: "steer-1", Action: seam.LiveControlSteer, Mode: "forceful", Text: "stop and do this instead",
		Target: seam.LiveControlTarget{OperationID: "op"}, Actor: seam.LiveControlActor{PrincipalID: "p", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "p"}}}
}

// A forceful steer cancels the operation before its text is queued.
func TestForcefulSteerCancelsBeforeQueueingItsText(t *testing.T) {
	a, store, op := forcefulFixture(true)
	_, _ = a.controlInboxSteer(context.Background(), store, forcefulRequest())
	if !store.cancelledFirst || !op.cancelRequested {
		t.Fatalf("the interrupt waited for the queue write: cancelledFirst=%v cancelRequested=%v", store.cancelledFirst, op.cancelRequested)
	}
}

// An actor who may not interrupt gets a queued steer and no cancel.
func TestForcefulSteerWithoutInterruptAuthorityDoesNotCancel(t *testing.T) {
	a, store, op := forcefulFixture(false)
	_, _ = a.controlInboxSteer(context.Background(), store, forcefulRequest())
	if store.cancelledFirst || op.cancelRequested {
		t.Fatalf("an actor without interrupt authority cancelled the operation: %+v", op)
	}
}

// If the text cannot be queued after the interrupt, the error still comes back.
func TestForcefulSteerReportsQueueFailureAfterInterrupt(t *testing.T) {
	a, store, op := forcefulFixture(true)
	store.submitErr = errors.New("queue unavailable")
	if _, err := a.controlInboxSteer(context.Background(), store, forcefulRequest()); err == nil || !op.cancelRequested {
		t.Fatalf("queue failure was swallowed or the interrupt was lost: %v", err)
	}
}
