package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareInboxBoundary(ctx context.Context, job *dispatchJob, working *seam.WorkingTurnSequence) error {
	store, ok := a.store.(seam.InboxStore)
	if !ok || working == nil || job == nil {
		return nil
	}
	job.inboxBoundaryHumanInput = ""
	var batch seam.InboxBatch
	var err error
	if scope := a.goalChildToolRoundScope(ctx, job); scope == seam.InboxScopeAll {
		batch, err = store.PrepareInboxTurn(ctx, currentOrdinaryTarget(a, job), working.Revision)
	} else if scoped, ok := a.store.(seam.InboxScopedTurnStore); ok {
		batch, err = scoped.PrepareInboxTurnScoped(ctx, currentOrdinaryTarget(a, job), working.Revision, scope)
	} else {
		// This store cannot leave the held work behind, so the round takes
		// nothing; the person's input is delivered when the turn ends.
		a.logWith(job.op.operationID, job.op.traceID).Debug("message: tool round takes no queued input; the goal holds this conversation's woken work",
			"conversation_id", job.op.conversationID, "cause", "inbox store cannot take only the person's input")
		return nil
	}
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
	a.mergeToolRoundGoalControlEvents(ctx, job, batch.Items)
	working.Turns = append(working.Turns, *batch.Turn)
	working.Revision = batch.Revision
	job.inboxBoundaryItems = inboxIDs(batch.Items)
	a.logChildResultDelivery(job.op.conversationID, job.op.operationID, "tool_boundary", batch.Items)
	a.noteSummaryWork(job.op, "delivered_input", "")
	a.observeCompactionInboxIntent(job, batch.Items)
	for _, item := range batch.Items {
		if item.Origin == "operator" {
			job.inboxBoundaryHumanInput = item.ItemID
		}
	}
	return nil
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
		if job.currentAttemptEffect {
			state, cause = seam.InboxStateFailed, "provider_handoff_unconfirmed"
		} else if cause == string(seam.CodeGoalNotActive) || seam.GoalNotActiveReason(cause) {
			state = seam.InboxStatePending
		}
	}
	// The delivery outcome is written even after the turn's context ended, and
	// no deadline cuts the write short.
	capture := context.WithoutCancel(ctx)
	start, boundary := job.op.inboxStartItems, job.inboxBoundaryItems
	if dispatched {
		// The provider took this input even if persisting that fact fails.
		if id := deliveredHumanInboxID(job); id != "" {
			job.setLatestHumanInputID(id)
		}
	}
	job.op.inboxStartItems, job.inboxBoundaryItems = nil, nil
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
