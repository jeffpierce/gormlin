package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type abandonedInboxHold struct {
	inboxAcceptedTestHold
	abandoned seam.OpaqueID
}

func (h *abandonedInboxHold) Abandon(op seam.OpaqueID) error {
	h.abandoned = op
	return nil
}

func stoppedInboxStartFixture() (*Authority, *opState, *pendingGUIAttempt, *abandonedInboxHold) {
	conversation, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	hold := &abandonedInboxHold{}
	op := &opState{conversationID: conversation, operationID: operation}
	job := &dispatchJob{op: op, cmd: seam.SendCommand{Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}}}}}
	pending := &pendingGUIAttempt{job: job, hold: hold}
	op.pendingGUI = pending
	a := &Authority{store: &pendingWorkTestStore{newFakeStore()}, inFlight: map[seam.OpaqueID]*opState{operation: op},
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a, op, pending, hold
}

// Stop ends an operation that is still waiting for its queued batch's
// admission to be confirmed: it leaves the running operations, its hold on
// the batch is dropped, and a second Stop finds nothing left to stop.
func TestStopEndsOperationWaitingOnInboxAdmission(t *testing.T) {
	a, op, _, hold := stoppedInboxStartFixture()
	outcome, err := a.Cancel(context.Background(), op.operationID)
	if err != nil || outcome != seam.CancelledBeforeStart {
		t.Fatalf("stop: outcome=%v err=%v", outcome, err)
	}
	if hold.abandoned != op.operationID || op.pendingGUI != nil {
		t.Fatalf("hold kept after stop: abandoned=%q pending=%t", hold.abandoned, op.pendingGUI != nil)
	}
	if active, err := a.IsOperationActive(context.Background(), op.operationID); err != nil || active {
		t.Fatalf("stopped operation still active: active=%v err=%v", active, err)
	}
	if outcome, err = a.Cancel(context.Background(), op.operationID); err != nil || outcome != seam.CancelNotFound {
		t.Fatalf("second stop: outcome=%v err=%v", outcome, err)
	}
}

// A Stop that arrives while the admission is being checked ends the operation
// when that check finishes without confirming it.
func TestStopDuringAdmissionCheckEndsOperationAfterIt(t *testing.T) {
	a, op, pending, hold := stoppedInboxStartFixture()
	pending.retrying = true
	if outcome, err := a.Cancel(context.Background(), op.operationID); err != nil || outcome != seam.CancelledBeforeStart {
		t.Fatalf("stop: outcome=%v err=%v", outcome, err)
	}
	if hold.abandoned != "" || op.pendingGUI != pending {
		t.Fatal("stop interrupted an admission check in progress")
	}
	pending.retrying = false
	handled, err := a.reconcilePendingInboxStart(context.Background(), seam.AttachmentCoordinate{ConversationID: op.conversationID, Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}})
	if !handled || err == nil {
		t.Fatalf("unconfirmed check: handled=%v err=%v", handled, err)
	}
	if hold.abandoned != op.operationID || op.pendingGUI != nil || len(a.inFlight) != 0 {
		t.Fatalf("stopped operation kept after its check: abandoned=%q pending=%t running=%d", hold.abandoned, op.pendingGUI != nil, len(a.inFlight))
	}
}
