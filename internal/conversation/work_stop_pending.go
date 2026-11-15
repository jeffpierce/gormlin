package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// requestPendingWorkStop records the exact request without waiting on the
// admission writer. The writer delivers it after releasing its global lock.
func requestPendingWorkStop(ctx context.Context, origin seam.OpaqueID, identity seam.WorkProducerIdentity, cause seam.WorkStopCause) (bool, error) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	pending := b.pending
	if pending == nil {
		b.mu.Unlock()
		return false, nil
	}
	if pending.producer != identity {
		b.mu.Unlock()
		return true, admissionProtocol("work_origin_producer_mismatch", "The work origin belongs to a different producer.")
	}
	if pending.stopCause == "" {
		pending.stopCause = cause
	}
	pending.requested = true
	operation := pending.operation
	stopErr := pending.stopErr
	b.mu.Unlock()
	if stopErr != nil {
		return true, unsettledWorkAdmission(operation, stopErr)
	}
	return true, unsettledWorkAdmission(operation, errors.New("the stop request is retained while the exact admission settles"))
}

// The caller releases workAdmitMu before entering this function. Never call
// the message authority while a conversation owner boundary is held.
func deliverPendingWorkStop(ctx context.Context, origin seam.OpaqueID) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	pending := b.pending
	if pending == nil || !pending.requested || pending.stopped || pending.stopping || pending.stopErr != nil {
		b.mu.Unlock()
		return
	}
	pending.stopping = true
	pending.stopDone = make(chan struct{})
	stop := pending.stop
	cause := pending.stopCause
	b.mu.Unlock()
	var outcome seam.CancelOutcome
	var stopErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				stopErr = errors.New("work stop callback panicked")
			}
		}()
		if stop == nil {
			stopErr = errors.New("the exact message cancellation owner is unavailable")
			return
		}
		outcome, stopErr = stop(context.WithoutCancel(ctx), cause)
		if stopErr == nil && outcome != seam.CancelledBeforeStart {
			stopErr = fmt.Errorf("the pending operation cancellation was not confirmed before dispatch: %s", outcome)
		}
	}()
	b.mu.Lock()
	pending.stopping = false
	pending.stopErr = stopErr
	pending.stopped = stopErr == nil
	close(pending.stopDone)
	b.mu.Unlock()
}
