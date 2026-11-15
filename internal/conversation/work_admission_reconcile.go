package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReconcileWorkDispatch resumes only the process-owned original operation.
// It neither selects a provider nor creates another invocation or receipt.
func (w *WorkDispatch) ReconcileWorkDispatch(ctx context.Context, original seam.SendCommand, accepted seam.Accepted) (err error) {
	if err = w.valid(); err != nil {
		return err
	}
	_, sendJSON, err := freezeWorkSend(original)
	if err != nil {
		return err
	}
	_, acceptedJSON, err := freezeWorkAccepted(accepted)
	if err != nil {
		return err
	}
	commandJSON, err := json.Marshal(w.command)
	if err != nil {
		return err
	}
	b := workAdmissionBoundaryFor(w.command.WorkOriginID)
	b.mu.Lock()
	pending := b.pending
	if pending == nil || pending.operation != accepted.OperationID || pending.producer != w.producer.identity ||
		pending.entry.CommandJSON != string(commandJSON) || pending.sendJSON != sendJSON || pending.acceptedJSON != acceptedJSON || !pending.retainUntilHandoff {
		b.mu.Unlock()
		return admissionConflict("work_reconcile_identity", "The original work admission does not match this request.")
	}
	if pending.reconciling {
		b.mu.Unlock()
		return unsettledWorkAdmission(pending.operation, errors.New("the original work admission is already being reconciled"))
	}
	pending.reconciling = true
	published := pending.published
	if pending.requested && !pending.stopped && !pending.stopping && pending.stop != nil {
		pending.stopErr = nil
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.pending == pending {
			pending.reconciling = false
		}
		b.mu.Unlock()
	}()
	if !published {
		claim, claimErr := resumeOwnedCommand(commandOwnerDispatch, w.command.CommandID, workCommandReservationIdentity(w.command, w.producer.identity), pending.operation)
		if claimErr != nil {
			return unsettledWorkAdmission(pending.operation, claimErr)
		}
		completed := false
		defer func() { claim.Finish(completed) }()
		ctx = withCommandClaim(ctx, claim)
		if err = w.store.reconcileDispatchAdmission(ctx, pending.send, pending.accepted, &w.command); err != nil {
			return unsettledWorkAdmission(pending.operation, err)
		}
		b.mu.Lock()
		settled := b.pending == pending && pending.claimSettled
		b.mu.Unlock()
		if !settled {
			if err = w.store.settleInboxClaimAdmission(ctx, pending.send.InboxItems, pending.operation, true); err != nil {
				return unsettledWorkAdmission(pending.operation, err)
			}
			markPendingWorkClaimSettled(w.command.WorkOriginID, pending.operation)
		}
		if err = finishWorkAdmission(ctx, w.command.WorkOriginID, pending.entry); err != nil {
			return err
		}
		completed = true
		return nil
	}
	return finishWorkAdmission(ctx, w.command.WorkOriginID, pending.entry)
}
