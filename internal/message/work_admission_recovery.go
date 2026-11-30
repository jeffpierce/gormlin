package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A work admission that fails or panics is over at once: the conversation owner
// closes its side where it failed and this package releases the operation, so
// nothing is retained and no capacity is counted. Only the short handoff after
// an admission succeeded (the owner queues the exact job, then acknowledges)
// keeps a pending entry, until that acknowledgement.
type retainedWorkOwner interface {
	seam.WorkDispatchAdmissionRetainedStop
	CompleteRetainedWorkDispatch(seam.OpaqueID) error
}

type retainedWorkCallKey struct{}
type retainedWorkCall struct{ owner retainedWorkOwner }

func (a *Authority) beginRetainedWork(ctx context.Context, owner retainedWorkOwner, cmd seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (*seam.Accepted, error) {
	return owner.BeginWorkDispatchWithRetainedStop(ctx, cmd, accepted, stop)
}

type pendingWorkAttempt struct {
	job          *dispatchJob
	accepted     seam.Accepted
	pooled       *poolPick
	owner        retainedWorkOwner
	retrying     bool // guarded by Authority.mu
	acknowledged bool // guarded by Authority.mu
}

// retryPendingWork is reached only from a new host capability whose Prepare
// named an operation still waiting for its handoff acknowledgement.
//
// handedOff is true once the retained job was passed on to dispatch, whose
// turn then writes the event; otherwise the caller writes this call's own.
func (a *Authority) retryPendingWork(ctx context.Context, admission seam.WorkDispatchAdmission, pendingErr *seam.WorkAdmissionUnsettledError) (out seam.WorkSendResult, handedOff bool, err error) {
	if !a.beginSend() {
		return out, false, pendingErr
	}
	defer a.admissionWG.Done()
	a.mu.Lock()
	op := a.inFlight[pendingErr.OperationID]
	if op == nil || op.pendingWork == nil || op.pendingWork.retrying {
		a.mu.Unlock()
		return out, false, pendingErr
	}
	pending := op.pendingWork
	pending.retrying = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		pending.retrying = false
		a.mu.Unlock()
	}()
	return a.finishRetainedWork(ctx, pending)
}

// finishRetainedWork confirms the conversation handoff before making a job
// runnable. A failed acknowledgment leaves the same job held for one more try,
// while an acknowledged retry never publishes a second queue entry.
func (a *Authority) finishRetainedWork(ctx context.Context, pending *pendingWorkAttempt) (out seam.WorkSendResult, handedOff bool, err error) {
	op := pending.job.op
	a.mu.Lock()
	acknowledged := pending.acknowledged
	a.mu.Unlock()
	if !acknowledged {
		if err := pending.owner.CompleteRetainedWorkDispatch(op.operationID); err != nil {
			return out, false, &seam.WorkAdmissionUnsettledError{OperationID: op.operationID, Cause: err}
		}
		a.mu.Lock()
		pending.acknowledged = true
		a.mu.Unlock()
	}
	// Close waits for admissionWG, so accepted work cannot be stranded between
	// this handoff and its dispatch queue even if shutdown begins concurrently.
	accepted, err := a.finishAcceptedSend(ctx, pending.job, pending.accepted, pending.pooled, a.logWith(op.operationID, op.traceID), pending)
	// Only an owner change stops it before the queue; then whoever took the
	// work ends its turn, and this call writes its own event.
	var notQueued *seam.WorkAdmissionUnsettledError
	return seam.WorkSendResult{Accepted: accepted}, !errors.As(err, &notQueued), err
}

// releasePendingWorkOnShutdown detaches the exact callback and releases its
// pinned lease outside Authority.mu; it does not assert any admission outcome.
func (a *Authority) releasePendingWorkOnShutdown() {
	a.mu.Lock()
	var pending []*pendingWorkAttempt
	var released []seam.OpaqueID
	for id, op := range a.inFlight {
		if op.pendingWork == nil {
			continue
		}
		pending = append(pending, op.pendingWork)
		op.pendingWork = nil
		delete(a.inFlight, id)
		a.poolOwnerRevision++
		released = append(released, op.conversationID)
	}
	a.mu.Unlock()
	for _, conversationID := range released {
		a.notifyWork(conversationID)
	}
	for _, p := range pending {
		func() {
			defer p.job.provider.release()
			defer func() {
				if recover() != nil {
					a.log.Error("message: retained work owner release panicked", "module", "message", "operation_id", p.job.op.operationID,
						"effect", "the admission remains unresolved and its runtime lease is released")
				}
			}()
			p.owner.ReleaseRetainedWorkDispatch(p.job.op.operationID)
		}()
		endReleasedTurn(p.job.op.turn)
	}
}
