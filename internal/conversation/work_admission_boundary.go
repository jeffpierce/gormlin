package conversation

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A boundary is per immutable origin, never held over I/O or callbacks.
var workAdmissionBoundaries sync.Map // map[seam.OpaqueID]*workAdmissionBoundary

type workAdmissionBoundary struct {
	mu               sync.Mutex
	pending          *pendingWorkAdmission
	lastAcknowledged seam.OpaqueID
	lastCommand      seam.OpaqueID
	lastProducer     seam.WorkProducerIdentity
}

type pendingWorkAdmission struct {
	operation          seam.OpaqueID
	producer           seam.WorkProducerIdentity
	entry              workInvocationStored
	send               seam.SendCommand
	sendJSON           string
	accepted           seam.Accepted
	acceptedJSON       string
	claimSettled       bool
	reconciling        bool
	retainUntilHandoff bool
	published          bool
	stop               func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)
	stopDone           chan struct{}
	stopErr            error
	stopCause          seam.WorkStopCause
	requested          bool
	stopping           bool
	stopped            bool
}

func workAdmissionBoundaryFor(origin seam.OpaqueID) *workAdmissionBoundary {
	value, _ := workAdmissionBoundaries.LoadOrStore(origin, &workAdmissionBoundary{})
	return value.(*workAdmissionBoundary)
}

func unsettledWorkAdmission(operation seam.OpaqueID, cause error) error {
	return &seam.WorkAdmissionUnsettledError{OperationID: operation, Cause: cause}
}

func (w *WorkDispatch) admitAtWorkBoundary(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, entry workInvocationStored, sendJSON, acceptedJSON string, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error), retainedOwner bool) error {
	b := workAdmissionBoundaryFor(w.command.WorkOriginID)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil {
		return unsettledWorkAdmission(b.pending.operation, errors.New("a prior work admission has not settled"))
	}
	stopped, err := readChildStop(ctx, w.producer, w.command.WorkOriginID)
	if err != nil {
		return err
	}
	if stopped != nil {
		return childStopRefusal()
	}
	if err := requireNoWorkOperatorStop(ctx, w.command.WorkOriginID); err != nil {
		return err
	}
	b.pending = &pendingWorkAdmission{operation: accepted.OperationID, producer: w.producer.identity, stop: stop,
		entry: entry, send: cmd, sendJSON: sendJSON, accepted: accepted, acceptedJSON: acceptedJSON, claimSettled: len(cmd.InboxItems) == 0, retainUntilHandoff: retainedOwner}
	if err := joinAdmitDispatch(ctx, cmd, accepted, *cmd.Origin, cmd.Origin.Endpoint); err != nil {
		// The journal rejected before publication. A panic, however, leaves
		// the exact pending operation held because its effect is unknown.
		b.pending = nil
		return err
	}
	return nil
}

func markPendingWorkClaimSettled(origin, operation seam.OpaqueID) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil && b.pending.operation == operation {
		b.pending.claimSettled = true
	}
}

// finishWorkAdmission waits outside the boundary until an already-requested
// exact cancellation has reached the message owner, before allowing queueing.
func finishWorkAdmission(ctx context.Context, origin seam.OpaqueID, entry workInvocationStored) error {
	b := workAdmissionBoundaryFor(origin)
	for {
		b.mu.Lock()
		pending := b.pending
		if pending == nil || pending.operation != seam.OpaqueID(entry.OperationID) {
			b.mu.Unlock()
			return unsettledWorkAdmission(seam.OpaqueID(entry.OperationID), errors.New("the exact admission owner changed"))
		}
		if pending.stopErr != nil {
			err := unsettledWorkAdmission(pending.operation, pending.stopErr)
			b.mu.Unlock()
			return err
		}
		if pending.stopping {
			done := pending.stopDone
			b.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return unsettledWorkAdmission(pending.operation, ctx.Err())
			}
		}
		if pending.requested && !pending.stopped {
			b.mu.Unlock()
			deliverPendingWorkStop(ctx, origin)
			continue
		}
		if !pending.published {
			work.mu.Lock()
			work.invocations[origin] = append(work.invocations[origin], entry)
			work.mu.Unlock()
			pending.published = true
			signalWork(WorkChangeInvocation)
		}
		if !pending.retainUntilHandoff {
			b.pending = nil
		}
		b.mu.Unlock()
		return nil
	}
}

func pendingWorkAdmissionError(origin seam.OpaqueID) error {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		return nil
	}
	if b.pending.stopErr != nil {
		return unsettledWorkAdmission(b.pending.operation, b.pending.stopErr)
	}
	return unsettledWorkAdmission(b.pending.operation, errors.New("the exact work admission needs reconciliation"))
}

// The message owner releases an undispatched operation after an admission
// error. Do not retain its callback or imply that later Stop can still reach
// that no-longer-registered operation.
func detachPendingWorkAdmission(origin, operation seam.OpaqueID) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil && b.pending.operation == operation {
		b.pending.stop = nil
	}
}

func detachQualifiedPendingWorkAdmission(origin, operation seam.OpaqueID, producer seam.WorkProducerIdentity) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil && b.pending.operation == operation && b.pending.producer == producer {
		b.pending.stop = nil
	}
}

// WorkInvocationPresence is the host-only checked read used when absence has
// lifecycle meaning; an entered admission is neither an invocation nor proof
// that one is absent.
func (s *Store) WorkInvocationPresence(origin seam.OpaqueID) (bool, error) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil {
		return false, unsettledWorkAdmission(b.pending.operation, errors.New("the exact work admission needs reconciliation"))
	}
	work.mu.Lock()
	defer work.mu.Unlock()
	return len(work.invocations[origin]) != 0, nil
}

func commitUnadmittedStop(ctx context.Context, st *childState, producer *WorkProducer, receipt seam.ChildStopReceipt, guard ChildControlGuard) (seam.ChildStopReply, bool, error) {
	origin := receipt.Command.ChildWorkOriginID
	check, release, err := acquireChildControlGuard(ctx, guard)
	if release != nil {
		defer release()
	}
	if err != nil {
		return seam.ChildStopReply{}, false, err
	}
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	defer b.mu.Unlock()
	if guard != nil && check == nil {
		return seam.ChildStopReply{}, false, admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
	}
	if b.pending != nil {
		if check != nil {
			unlock, checkErr := check()
			if unlock != nil {
				defer unlock()
			}
			if checkErr != nil {
				return seam.ChildStopReply{}, false, checkErr
			}
			if unlock == nil {
				return seam.ChildStopReply{}, false, admissionProtocol("child_control_guard_missing", "The child control revision is unavailable.")
			}
		}
		if b.pending.producer != producer.identity {
			return seam.ChildStopReply{}, false, admissionProtocol("work_origin_producer_mismatch", "The work origin belongs to a different producer.")
		}
		return seam.ChildStopReply{}, false, unsettledWorkAdmission(b.pending.operation, errors.New("the child admission is still settling"))
	}
	prior, err := readChildStop(ctx, producer, origin)
	if err != nil {
		return seam.ChildStopReply{}, false, err
	}
	var out seam.ChildStopReply
	created := false
	if prior != nil {
		out = seam.ChildStopReply{Disposition: "stopped", Stop: prior}
	} else {
		invocation, readErr := readWorkInvocation(ctx, origin)
		if readErr == nil {
			out = seam.ChildStopReply{Disposition: "already_admitted", Invocation: &invocation.Invocation}
		} else if !isWorkInvocationMissing(readErr) {
			return seam.ChildStopReply{}, false, readErr
		} else {
			st.mu.Lock()
			defer st.mu.Unlock()
			created = true
			out = seam.ChildStopReply{Disposition: "stopped", Stop: &receipt}
		}
	}
	// The revision fence is last: no state reads or blocking locks happen while
	// it is held. The work boundary still prevents another admission or Stop.
	if check != nil {
		unlock, checkErr := check()
		if unlock != nil {
			defer unlock()
		}
		if checkErr != nil {
			return seam.ChildStopReply{}, false, checkErr
		}
		if unlock == nil {
			return seam.ChildStopReply{}, false, admissionProtocol("child_control_guard_missing", "The child control revision is unavailable.")
		}
	}
	if created {
		st.stops[origin] = receipt
		signalWork(WorkChangeStop)
	}
	return out, created, nil
}
