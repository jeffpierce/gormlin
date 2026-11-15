package message

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Capacity is reserved before entering any work admission callback. A failed
// callback can therefore always retain its exact owner without an unbounded
// number of pinned runtime leases.
const maxPendingWorkAdmissions = 64

type retainedWorkOwner interface {
	seam.WorkDispatchAdmissionRetainedStop
	seam.WorkDispatchAdmissionReconciler
	CompleteRetainedWorkDispatch(seam.OpaqueID) error
}

type retainedWorkCallKey struct{}
type retainedWorkCall struct{ owner retainedWorkOwner }

type retainedWorkError struct {
	err   error
	owner retainedWorkOwner
}

func (e *retainedWorkError) Error() string { return e.err.Error() }
func (e *retainedWorkError) Unwrap() error { return e.err }

type retainedWorkPanic struct {
	value    any
	owner    retainedWorkOwner
	accepted seam.Accepted
}

func (a *Authority) beginRetainedWork(ctx context.Context, owner retainedWorkOwner, cmd seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (result *seam.Accepted, err error) {
	defer func() {
		if value := recover(); value != nil {
			panic(retainedWorkPanic{value: value, owner: owner, accepted: accepted})
		}
	}()
	result, err = owner.BeginWorkDispatchWithRetainedStop(ctx, cmd, accepted, stop)
	var pending *seam.WorkAdmissionUnsettledError
	if errors.As(err, &pending) {
		err = &retainedWorkError{err: err, owner: owner}
	}
	return result, err
}

type pendingWorkAttempt struct {
	job          *dispatchJob
	accepted     seam.Accepted
	pooled       *poolPick
	owner        retainedWorkOwner
	retrying     bool // guarded by Authority.mu
	reconciled   bool // guarded by Authority.mu
	acknowledged bool // guarded by Authority.mu
}

func (a *Authority) reserveWorkAdmissionSlot(op *opState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.workAdmissionSlots >= maxPendingWorkAdmissions {
		return false
	}
	a.workAdmissionSlots++
	op.workAdmissionSlot = true
	return true
}

func (a *Authority) releaseWorkAdmissionSlotLocked(op *opState) {
	if op.workAdmissionSlot {
		op.workAdmissionSlot = false
		a.workAdmissionSlots--
	}
}

func (a *Authority) releaseWorkAdmissionSlot(op *opState) {
	a.mu.Lock()
	a.releaseWorkAdmissionSlotLocked(op)
	a.mu.Unlock()
}

// retryPendingWork is reached only from a new host capability whose Prepare
// named the retained operation. The conversation owner verifies the complete
// producer and immutable request before repairing the original admission.
func (a *Authority) retryPendingWork(ctx context.Context, admission seam.WorkDispatchAdmission, pendingErr *seam.WorkAdmissionUnsettledError) (seam.WorkSendResult, error) {
	var out seam.WorkSendResult
	reconciler, ok := admission.(seam.WorkDispatchAdmissionReconciler)
	if !ok || !a.beginSend() {
		return out, pendingErr
	}
	defer a.admissionWG.Done()
	a.mu.Lock()
	op := a.inFlight[pendingErr.OperationID]
	if op == nil || op.pendingWork == nil || op.pendingWork.retrying {
		a.mu.Unlock()
		return out, pendingErr
	}
	pending := op.pendingWork
	pending.retrying = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		pending.retrying = false
		a.mu.Unlock()
	}()
	return a.finishRetainedWork(ctx, pending, reconciler)
}

// finishRetainedWork confirms the conversation handoff before making a job
// runnable. A failed or panicked acknowledgment leaves the same job held,
// while an acknowledged retry never publishes a second queue entry.
func (a *Authority) finishRetainedWork(ctx context.Context, pending *pendingWorkAttempt, reconciler seam.WorkDispatchAdmissionReconciler) (seam.WorkSendResult, error) {
	var out seam.WorkSendResult
	op := pending.job.op
	a.mu.Lock()
	reconciled, acknowledged := pending.reconciled, pending.acknowledged
	a.mu.Unlock()
	if !reconciled {
		if reconciler == nil {
			return out, &seam.WorkAdmissionUnsettledError{OperationID: op.operationID, Cause: errors.New("original work reconciliation is unavailable")}
		}
		if err := reconciler.ReconcileWorkDispatch(ctx, pending.job.cmd, pending.accepted); err != nil {
			var unsettled *seam.WorkAdmissionUnsettledError
			if errors.As(err, &unsettled) {
				return out, err
			}
			var typed seam.TypedError
			if errors.As(err, &typed) {
				return out, err
			}
			return out, &seam.WorkAdmissionUnsettledError{OperationID: op.operationID, Cause: err}
		}
		a.mu.Lock()
		pending.reconciled = true
		a.mu.Unlock()
	}
	if !acknowledged {
		if err := pending.owner.CompleteRetainedWorkDispatch(op.operationID); err != nil {
			return out, &seam.WorkAdmissionUnsettledError{OperationID: op.operationID, Cause: err}
		}
		a.mu.Lock()
		pending.acknowledged = true
		a.mu.Unlock()
	}
	// Close waits for admissionWG, so accepted work cannot be stranded between
	// this handoff and its dispatch queue even if shutdown begins concurrently.
	accepted, err := a.finishAcceptedSend(ctx, pending.job, pending.accepted, pending.pooled, a.logWith(op.operationID, op.traceID), pending, nil)
	return seam.WorkSendResult{Accepted: accepted}, err
}

// releasePendingWorkOnShutdown detaches the exact callback and releases its
// pinned lease outside Authority.mu; it does not assert any admission outcome.
func (a *Authority) releasePendingWorkOnShutdown() {
	a.mu.Lock()
	var pending []*pendingWorkAttempt
	for id, op := range a.inFlight {
		if op.pendingWork == nil {
			continue
		}
		pending = append(pending, op.pendingWork)
		op.pendingWork = nil
		a.releaseWorkAdmissionSlotLocked(op)
		delete(a.inFlight, id)
		a.poolOwnerRevision++
	}
	a.mu.Unlock()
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
		a.log.Log(context.Background(), slog.LevelWarn, "message: unresolved work admission released at shutdown", "module", "message", "operation_id", p.job.op.operationID,
			"command_id", p.job.cmd.CommandID, "effect", "the admission remains unresolved; no provider work was started")
	}
}
