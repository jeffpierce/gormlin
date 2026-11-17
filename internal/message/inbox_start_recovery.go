package message

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxStartReconciler interface {
	ReconcileInboxStartAdmission(context.Context, seam.SendCommand, seam.Accepted, seam.MessageCommandReservation) error
}

// pendingGUIAttempt owns the original accepted job while its exact inbox
// admission or batch transfer is unresolved. It never represents a new send.
type pendingGUIAttempt struct {
	job         *dispatchJob
	accepted    seam.Accepted
	pooled      *poolPick
	hold        seam.InboxStartHold
	reservation seam.MessageCommandReservation
	context     context.Context
	transferred bool
	retrying    bool
}

type retainedGUIPanic struct {
	value    any
	accepted seam.Accepted
}

func (a *Authority) retainInboxStart(ctx context.Context, job *dispatchJob, accepted seam.Accepted, pooled *poolPick) (*pendingGUIAttempt, error) {
	hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold)
	state, _ := ctx.Value(messageReservationKey{}).(*messageReservationState)
	if hold == nil {
		return nil, errors.New("the original inbox admission owner is unavailable")
	}
	pending := &pendingGUIAttempt{job: job, accepted: accepted, pooled: pooled, hold: hold, context: context.WithoutCancel(ctx)}
	var qualificationErr error
	if state == nil || state.reservation == nil || state.operation != job.op.operationID {
		qualificationErr = errors.New("the original inbox command reservation is unavailable")
	} else {
		pending.reservation = state.reservation
	}
	a.mu.Lock()
	if job.op.pendingGUI != nil {
		a.mu.Unlock()
		return nil, ownerChanged("the original inbox admission owner changed")
	}
	job.op.pendingGUI = pending
	a.mu.Unlock()
	return pending, qualificationErr
}

func (a *Authority) releasePendingGUIOnShutdown() {
	a.mu.Lock()
	var pending []*pendingGUIAttempt
	for id, op := range a.inFlight {
		if op.pendingGUI == nil {
			continue
		}
		pending = append(pending, op.pendingGUI)
		op.pendingGUI = nil
		delete(a.inFlight, id)
		a.poolOwnerRevision++
	}
	a.mu.Unlock()
	for _, p := range pending {
		if !p.transferred {
			_ = p.hold.MarkUncertain(p.job.op.operationID)
		}
		p.job.provider.release()
		a.log.Log(context.Background(), slog.LevelWarn, "message: unresolved inbox admission released at shutdown", "module", "message",
			"operation_id", p.job.op.operationID, "command_id", p.job.cmd.CommandID, "effect", "the original batch remains held for recovery")
	}
}

// reconcilePendingInboxStart is reached by the normal bounded inbox activation
// loop. It never resolves a new route, mints an operation, or queues twice.
func (a *Authority) reconcilePendingInboxStart(ctx context.Context, coord seam.AttachmentCoordinate) (bool, error) {
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return false, errors.New("conversation inbox authority is closing")
	}
	var pending *pendingGUIAttempt
	for _, op := range a.inFlight {
		if op.conversationID == coord.ConversationID && op.pendingGUI != nil {
			pending = op.pendingGUI
			break
		}
	}
	if pending == nil {
		a.mu.Unlock()
		return false, nil
	}
	if pending.retrying {
		a.mu.Unlock()
		return true, &seam.InboxStartAdmissionUnsettledError{OperationID: pending.job.op.operationID, Cause: ownerChanged("the exact inbox admission is already being checked")}
	}
	if pending.job.cmd.Origin == nil || pending.job.cmd.Origin.Endpoint.PrincipalID != coord.Endpoint.PrincipalID {
		a.mu.Unlock()
		return true, workRefusal("inbox_start_principal_mismatch", "The queued batch belongs to a different principal.")
	}
	pending.retrying = true
	a.admissionWG.Add(1)
	transferred := pending.transferred
	a.mu.Unlock()
	defer a.admissionWG.Done()
	defer func() {
		// A Stop that arrived during this attempt ends the operation once the
		// attempt has finished without confirming its admission.
		a.mu.Lock()
		pending.retrying = false
		var stopped *pendingGUIAttempt
		if op := pending.job.op; op.cancelRequested && op.pendingGUI == pending {
			stopped = a.detachPendingInboxStartLocked(op)
		}
		a.mu.Unlock()
		if stopped != nil {
			a.abandonInboxStart(pending.job.op, stopped)
		}
	}()
	if !transferred {
		reconciler, ok := a.store.(inboxStartReconciler)
		if !ok || pending.reservation == nil {
			if marker, ok := pending.hold.(interface{ MarkRecoveryUnavailable(seam.OpaqueID) error }); ok {
				_ = marker.MarkRecoveryUnavailable(pending.job.op.operationID)
			}
			return true, &seam.InboxStartAdmissionUnsettledError{OperationID: pending.job.op.operationID, Cause: errors.New("the exact inbox admission reconciler is unavailable")}
		}
		retryCtx, cancel := context.WithCancel(pending.context)
		stop := context.AfterFunc(ctx, cancel)
		defer func() { stop(); cancel() }()
		if err := reconciler.ReconcileInboxStartAdmission(retryCtx, pending.job.cmd, pending.accepted, pending.reservation); err != nil {
			_ = pending.hold.MarkUncertain(pending.job.op.operationID)
			return true, &seam.InboxStartAdmissionUnsettledError{OperationID: pending.job.op.operationID, Cause: err}
		}
		if err := pending.hold.TransferAccepted(pending.job.op.operationID); err != nil {
			_ = pending.hold.MarkUncertain(pending.job.op.operationID)
			return true, &seam.InboxStartAdmissionUnsettledError{OperationID: pending.job.op.operationID, Cause: err}
		}
		a.mu.Lock()
		pending.transferred = true
		a.mu.Unlock()
	}
	accepted, err := a.finishAcceptedSend(ctx, pending.job, pending.accepted, pending.pooled,
		a.logWith(pending.job.op.operationID, pending.job.op.traceID), nil, pending)
	if err != nil && accepted.State == seam.AcceptanceAccepted {
		a.log.Warn("message: accepted inbox delivery notification failed", "module", "message", "operation_id", accepted.OperationID,
			"cause_type", typedCauseType(err), "effect", "the accepted operation retains the original batch")
		return true, nil
	}
	return true, err
}
