package message

import (
	"context"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareInboxBoundary(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence) error {
	store, ok := a.store.(seam.InboxStore)
	if !ok || working == nil || job == nil {
		return nil
	}
	batch, err := a.goalScopedInboxTurn(ctx, store, job, working.Revision)
	// An item that changed under the claim (a merge notice already dealt with,
	// a Main that moved) is gathered again, as when a batch starts a turn.
	for inboxBatchChanged(err) && ctx.Err() == nil {
		batch, err = a.goalScopedInboxTurn(ctx, store, job, working.Revision)
	}
	return a.retainInboxBoundary(job, working, batch, err)
}

func (a *Authority) retainInboxBoundary(job *dispatchJob, working *seam.WorkingTurnSequence, batch seam.InboxBatch, err error) error {
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "inbox_claim_write_failed" {
			return nil // The current turn can continue; the inbox remains queued.
		}
		return err
	}
	if batch.Turn == nil {
		return nil
	}
	working.Turns = append(working.Turns, *batch.Turn)
	working.Revision = batch.Revision
	job.inboxBoundaryItems = inboxIDs(batch.Items)
	job.inboxBoundaryBatch = batch.Items
	job.inboxBoundaryHumanInput = ""
	a.noteSummaryWork(job.op, "delivered_input", "")
	a.observeCompactionInboxIntent(job, batch.Items)
	for _, item := range batch.Items {
		if item.Origin == "operator" {
			job.inboxBoundaryHumanInput = item.ItemID
		}
	}
	return nil
}

// inboxSettlesAtFinalize says an attempt that ended without a completed turn
// leaves its inbox input for finalize to settle: it was sent and the provider
// did not accept it (no handoff), so a retry the provider accepts may still
// hand it over. When the provider answered with an error status (a 401, a
// 429, a 400) it took nothing: the attempt no longer counts as one that may
// have reached it, so finalize fails the input with the turn's own cause and
// the person can restore it to the composer. provider_handoff_unconfirmed is
// kept for a send whose answer never came.
func (a *Authority) inboxSettlesAtFinalize(job *dispatchJob, delivered bool, out seam.DispatchOutcome) bool {
	if delivered || !job.currentAttemptEffect {
		return false
	}
	if status := refusedStatus(out); status != 0 {
		job.currentAttemptEffect = false
		if n := len(job.op.inboxStartItems) + len(job.inboxBoundaryItems); n > 0 {
			a.log.Info("message: provider refused the inbox input", "module", "message", "operation_id", job.op.operationID,
				"provider_status", status, "items", n, "cause", "provider_answered_error_status",
				"effect", "unless a retry is accepted, the input is failed with the turn's cause and can be restored to the composer")
		}
	}
	return true
}

// refusedStatus is the HTTP status the provider answered the attempt with when
// it is not a success, else 0. A transport failure (no answer) is not a
// status: its evidence reads transport_error:<kind>.
func refusedStatus(out seam.DispatchOutcome) int {
	statuses := make([]string, 0, len(out.Evidence)+1)
	for _, ev := range out.Evidence {
		statuses = append(statuses, ev.ProviderStatus)
	}
	if out.Failure != nil {
		statuses = append(statuses, out.Failure.UnderlyingCause.ProviderStatus)
	}
	for _, s := range statuses {
		if code, err := strconv.Atoi(s); err == nil && code >= 300 && code <= 599 {
			return code
		}
	}
	return 0
}

// settleInboxDispatch consumes this dispatch's inbox batch once, even if
// a write is uncertain. Recovery owns the retained items in that case; a
// later retry or terminal receipt must not replace a possible Delivered write.
func (a *Authority) settleInboxDispatch(ctx context.Context, job *dispatchJob, delivered bool, cause string) {
	capture := seam.WithInboxDeliveryDiagnosticOwner(ctx)
	err := a.finishInboxDispatch(capture, job, delivered, cause)
	a.reportInboxWrite(ctx, job, "settle", err)
}

func (a *Authority) finishInboxDispatch(ctx context.Context, job *dispatchJob, dispatched bool, cause string) error {
	store, ok := a.store.(seam.InboxStore)
	if !ok || job == nil {
		return nil
	}
	if len(job.op.inboxStartItems)+len(job.inboxBoundaryItems) == 0 {
		return nil
	}
	state := seam.InboxStateDelivered
	if !dispatched {
		state = seam.InboxStateFailed
		if job.childWakeDeferred {
			state, cause = seam.InboxStatePending, seam.CauseGoalNotActive
		}
		if job.currentAttemptEffect {
			state, cause = seam.InboxStateFailed, "provider_handoff_unconfirmed"
		}
	}
	// The delivery outcome is written even after the turn's context ended, and
	// no deadline cuts the write short.
	capture := context.WithoutCancel(ctx)
	start, boundary := job.op.inboxStartItems, job.inboxBoundaryItems
	if dispatched {
		items := job.inboxBoundaryBatch
		if len(items) == 0 {
			for _, id := range boundary {
				if item, ok := a.readInboxClaim(id); ok {
					items = append(items, item)
				}
			}
		}
		a.mergeToolRoundGoalControlEvents(ctx, job, items)
		a.logChildResultDelivery(job.op.conversationID, job.op.operationID, "tool_boundary", items)
		// The provider took this input even if persisting that fact fails.
		if id := deliveredHumanInboxID(job); id != "" {
			job.setLatestHumanInputID(id)
		}
	}
	job.op.inboxStartItems, job.inboxBoundaryItems, job.inboxBoundaryBatch = nil, nil, nil
	var startErr, boundaryErr error
	if len(start) > 0 {
		startErr = store.FinishInbox(capture, start, job.op.operationID, state, cause)
	}
	if !dispatched && !job.currentAttemptEffect && ctx.Err() == context.Canceled {
		state = seam.InboxStatePending
	}
	if len(boundary) > 0 {
		boundaryErr = store.FinishInbox(capture, boundary, job.op.operationID, state, cause)
	}
	if boundaryErr != nil {
		return errors.Join(startErr, boundaryErr)
	}
	if job.working != nil {
		current := map[seam.OpaqueID]bool{}
		for _, id := range boundary {
			current[id] = true
		}
		for i := range job.working.Turns {
			for j := range job.working.Turns[i].ControlLinks {
				link := &job.working.Turns[i].ControlLinks[j]
				if current[link.InboxItemID] {
					link.InboxDeliveryState = state
				}
			}
		}
	}
	if !dispatched && !job.currentAttemptEffect && len(boundary) > 0 && job.working != nil {
		turns := job.working.Turns
		if len(turns) > 0 && len(turns[len(turns)-1].ControlLinks) > 0 && turns[len(turns)-1].ControlLinks[0].InboxItemID != "" {
			job.working.Turns = turns[:len(turns)-1]
			job.working.Revision--
		}
	}
	return startErr
}

func deliveredHumanInboxID(job *dispatchJob) seam.OpaqueID {
	var latest seam.OpaqueID
	for _, item := range job.cmd.InboxBatch {
		if item.Origin != "operator" {
			continue
		}
		for _, id := range job.op.inboxStartItems {
			if id == item.ItemID {
				latest = item.ItemID
				break
			}
		}
	}
	if job.inboxBoundaryHumanInput != "" {
		for _, id := range job.inboxBoundaryItems {
			if id == job.inboxBoundaryHumanInput {
				latest = job.inboxBoundaryHumanInput
				break
			}
		}
	}
	return latest
}
