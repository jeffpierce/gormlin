package message

import (
	"context"
	"errors"
	"strconv"
	"time"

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
	// The next request carries this batch; the previous one's effect says nothing about it.
	job.currentAttemptEffect, job.currentAttemptEffectAt = false, time.Time{}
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
// have reached it, so what the person typed fails with the turn's own cause and
// can be restored to the composer, and what the host or an agent sent waits for
// the next request. provider_handoff_unconfirmed is kept for a send whose answer
// never came.
func (a *Authority) inboxSettlesAtFinalize(job *dispatchJob, delivered bool, out seam.DispatchOutcome) bool {
	if delivered || !job.currentAttemptEffect {
		return false
	}
	if status := refusedStatus(out); status != 0 {
		job.currentAttemptEffect = false
		if n := len(job.op.inboxStartItems) + len(job.inboxBoundaryItems); n > 0 {
			a.log.Info("message: provider refused the inbox input", "module", "message", "operation_id", job.op.operationID,
				"provider_status", status, "items", n, "cause", "provider_answered_error_status",
				"effect", "unless a retry is accepted, typed input fails with the turn's cause and can be restored to the composer; job results, wakes and agent messages wait for the next request")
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

// inboxNoRequestSent is the cause of a boundary batch no request carried.
const inboxNoRequestSent = "no_request_sent"

// returnUnsentBoundary puts back the batch the last tool boundary claimed when
// the tool loop ended (a Stop, a turn-ending call) before any request went out.
// After a steer it goes in front of the steer's text in the next turn.
func (a *Authority) returnUnsentBoundary(ctx context.Context, job *dispatchJob) {
	if len(job.inboxBoundaryItems) != 0 && job.currentAttemptEffectAt.IsZero() {
		cause := inboxNoRequestSent
		if a.cutBySteer(job.op) {
			cause = seam.CauseInterruptedBySteer
		}
		a.settleInboxDispatch(ctx, job, false, cause)
	}
}

// settleInboxBeforeCommit takes input the provider did not take out of the
// working turns, or it would be in the transcript and in the queue. The input
// of a turn a steer cut is settled by returnCutTurnInput, once it is known
// whether the history has that turn.
func (a *Authority) settleInboxBeforeCommit(job *dispatchJob, failure *seam.TypedError) {
	if !seam.CutBySteer(wireOutcomeFor(failure.Code), failure) {
		a.settleInboxDispatch(context.Background(), job, false, string(failure.Code))
	}
}

// hostSentInbox splits claimed input into what the host or another agent sent
// and what the person typed. An item that cannot be read counts as typed.
func (a *Authority) hostSentInbox(ids []seam.OpaqueID, items []seam.InboxItem) (host, typed []seam.OpaqueID) {
	known := make(map[seam.OpaqueID]seam.InboxItem, len(items))
	for _, item := range items {
		known[item.ItemID] = item
	}
	for _, id := range ids {
		item, ok := known[id]
		if !ok {
			item, ok = a.readInboxClaim(id)
		}
		if ok && (item.Origin != seam.InboxOriginOperator || item.SourceRef == seam.InboxSourceReviewFeedback) {
			host = append(host, id)
		} else {
			typed = append(typed, id)
		}
	}
	return host, typed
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
	boundaryBatch := job.inboxBoundaryBatch
	if dispatched {
		items := boundaryBatch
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
	// What the host or an agent sent and no provider took waits for the next
	// request. The turn's own input settles as before when the turn was
	// stopped, or once a request went out: the turn then commits that input to
	// the transcript, where the next request reads it.
	stopped := ctx.Err() == context.Canceled || cause == inboxNoRequestSent || cause == seam.CauseInterruptedBySteer
	refused := state == seam.InboxStateFailed && !job.currentAttemptEffect && !stopped
	finish := func(ids []seam.OpaqueID, items []seam.InboxItem, keepHost bool) error {
		var host []seam.OpaqueID
		if keepHost {
			host, ids = a.hostSentInbox(ids, items)
		}
		var hostErr, err error
		if len(host) > 0 {
			hostErr = store.FinishInbox(capture, host, job.op.operationID, seam.InboxStatePending, seam.InboxCauseWaitsForRequest)
			a.log.Info("message: inbox input waits for the next request", "module", "message", "receipt", true, "conversation_id", job.op.conversationID,
				"operation_id", job.op.operationID, "item_ids", host, "cause", cause,
				"effect", "it goes along with the next request this conversation makes for another reason; it starts no turn itself")
		}
		if len(ids) > 0 {
			err = store.FinishInbox(capture, ids, job.op.operationID, state, cause)
		}
		return errors.Join(hostErr, err)
	}
	startErr := finish(start, job.cmd.InboxBatch, refused && !job.possibleProviderEffect && cause != string(seam.CodeCancelled))
	if !dispatched && !job.currentAttemptEffect && stopped {
		state = seam.InboxStatePending
	}
	boundaryErr := finish(boundary, boundaryBatch, refused)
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
