package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompleteRetainedWorkDispatch acknowledges that the original message owner
// has queued the exact job. The owner must invoke it outside its own locks.
// The first pending Stop is delivered before the boundary is released.
//
// The acknowledgement belongs to the exact retained operation and request. An
// operation that is no longer the retained one is refused rather than matched
// against a remembered earlier handoff, so an old operation cannot acknowledge
// a newer pending dispatch.
func (w *WorkDispatch) CompleteRetainedWorkDispatch(operation seam.OpaqueID) error {
	if w == nil || w.store == nil || w.producer == nil || operation == "" {
		return admissionProtocol("work_handoff_identity", "The original work handoff is unavailable.")
	}
	encoded, err := json.Marshal(w.command)
	if err != nil {
		return err
	}
	b := workAdmissionBoundaryFor(w.command.WorkOriginID)
	attemptedStop := false
	for {
		b.mu.Lock()
		pending := b.pending
		if pending == nil {
			// Nothing is retained to acknowledge: the admission settled, was
			// released, or never reached this boundary. A settled owner keeps its
			// own acknowledgement state; a second one here would speak for work
			// this boundary no longer holds.
			b.mu.Unlock()
			return admissionConflict("work_handoff_identity", "The original work handoff is not retained.")
		}
		if pending.operation != operation || pending.entry.CommandJSON != string(encoded) {
			b.mu.Unlock()
			return admissionConflict("work_handoff_identity", "The work handoff belongs to another operation or request.")
		}
		if !pending.retainUntilHandoff || !pending.published {
			b.mu.Unlock()
			return unsettledWorkAdmission(operation, errors.New("the original admission is not ready for handoff"))
		}
		if pending.stopping {
			b.mu.Unlock()
			return unsettledWorkAdmission(operation, errors.New("the original stop request is still settling"))
		}
		if pending.requested && !pending.stopped {
			if attemptedStop || pending.stop == nil {
				cause := pending.stopErr
				if cause == nil {
					cause = errors.New("the exact message cancellation owner is unavailable")
				}
				b.mu.Unlock()
				return unsettledWorkAdmission(operation, cause)
			}
			pending.stopErr = nil
			b.mu.Unlock()
			attemptedStop = true
			deliverPendingWorkStop(context.Background(), w.command.WorkOriginID)
			continue
		}
		b.pending = nil
		signalWorkAdmissionBoundaryLocked(b)
		b.mu.Unlock()
		return nil
	}
}
