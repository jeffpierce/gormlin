package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type unavailableInboxHold struct {
	inboxAcceptedTestHold
	marked seam.OpaqueID
}

func (h *unavailableInboxHold) MarkRecoveryUnavailable(op seam.OpaqueID) error {
	h.marked = op
	return nil
}

func TestInboxRecoveryOwnerUnavailableKeepsOriginalAttempt(t *testing.T) {
	conversation, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	hold := &unavailableInboxHold{}
	op := &opState{conversationID: conversation, operationID: operation}
	job := &dispatchJob{op: op, cmd: seam.SendCommand{Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}}}}}
	pending := &pendingGUIAttempt{job: job, hold: hold}
	op.pendingGUI = pending
	a := &Authority{store: &pendingWorkTestStore{newFakeStore()}, inFlight: map[seam.OpaqueID]*opState{operation: op}}
	handled, err := a.reconcilePendingInboxStart(context.Background(), seam.AttachmentCoordinate{ConversationID: conversation, Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}})
	if !handled || err == nil || hold.marked != operation || op.pendingGUI != pending || len(a.cmdQueue) != 0 {
		t.Fatalf("unavailable owner: handled=%v err=%v marked=%s pending=%t queued=%d", handled, err, hold.marked, op.pendingGUI == pending, len(a.cmdQueue))
	}
}
