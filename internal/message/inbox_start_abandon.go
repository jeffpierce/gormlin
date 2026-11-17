package message

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// detachPendingInboxStartLocked takes a stopped operation that is still
// waiting for its queued batch's admission to be confirmed out of the
// operations this host is running. It returns nil while a confirmation
// attempt is in progress; that attempt abandons the operation when it ends
// without confirming. Caller holds a.mu.
func (a *Authority) detachPendingInboxStartLocked(op *opState) *pendingGUIAttempt {
	gui := op.pendingGUI
	if gui == nil || gui.retrying {
		return nil
	}
	op.pendingGUI = nil
	if _, found := a.inFlight[op.operationID]; found {
		delete(a.inFlight, op.operationID)
		a.poolOwnerRevision++
	}
	return gui
}

// abandonInboxStart ends a stopped operation that never reached dispatch:
// Stop ends it like any other turn. Its route and its hold on the queued
// batch are released, and the ordinary inbox recovery settles what the
// admission wrote and makes the conversation usable again.
func (a *Authority) abandonInboxStart(op *opState, gui *pendingGUIAttempt) {
	holdReleased := gui.transferred
	if !gui.transferred {
		if hold, ok := gui.hold.(interface{ Abandon(seam.OpaqueID) error }); ok {
			holdReleased = hold.Abandon(op.operationID) == nil
		}
	}
	if reservation, ok := gui.reservation.(interface{ Abandon() }); ok {
		reservation.Abandon()
	}
	gui.job.provider.release()
	a.mu.Lock()
	coord, known := a.inboxOwners[op.conversationID]
	recover := known && !a.closing
	if recover {
		a.activeWG.Add(1)
	}
	a.mu.Unlock()
	a.log.Info("message: stopped operation ended before dispatch", "module", "message", "receipt", true,
		"operation_id", op.operationID, "conversation_id", op.conversationID, "command_id", gui.job.cmd.CommandID,
		"hold_released", holdReleased, "inbox_recovery_started", recover,
		"effect", "the conversation accepts input again; its queued batch is settled by inbox recovery")
	if recover {
		go func() {
			defer a.activeWG.Done()
			a.ResumeInbox(coord)
		}()
	}
}
