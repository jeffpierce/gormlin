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
	batch, err := store.PrepareInboxTurn(ctx, currentOrdinaryTarget(a, job), working.Revision)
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
		}
	}
	// The delivery outcome is written even after the turn's context ended, and
	// no deadline cuts the write short.
	capture := context.WithoutCancel(ctx)
	if err := store.FinishInbox(capture, job.op.inboxStartItems, job.op.operationID, state, cause); err != nil {
		return err
	}
	if !dispatched && !job.currentAttemptEffect && ctx.Err() == context.Canceled {
		state = "pending"
	}
	if err := store.FinishInbox(capture, job.inboxBoundaryItems, job.op.operationID, state, cause); err != nil {
		return err
	}
	if dispatched && state == seam.InboxStateDelivered {
		if id := deliveredHumanInboxID(job); id != "" {
			job.setLatestHumanInputID(id)
		}
	}
	if job.working != nil {
		current := map[seam.OpaqueID]bool{}
		for _, id := range job.inboxBoundaryItems {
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
	if !dispatched && !job.currentAttemptEffect && len(job.inboxBoundaryItems) > 0 && job.working != nil {
		turns := job.working.Turns
		if len(turns) > 0 && len(turns[len(turns)-1].ControlLinks) > 0 && turns[len(turns)-1].ControlLinks[0].InboxItemID != "" {
			job.working.Turns = turns[:len(turns)-1]
			job.working.Revision--
		}
	}
	job.op.inboxStartItems, job.inboxBoundaryItems = nil, nil
	return nil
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
