package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errChildBoundaryRescoped = errors.New("automatic child inbox input was held before redispatch")

func (a *Authority) dispatchWithUsage(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	outcome, err := a.dispatchUsageAttempt(ctx, job, adapter, req, sink)
	if err == errChildBoundaryRescoped {
		// The old prepared request can carry the held text in detached working
		// turns. Prepare a fresh request from the re-scoped canonical journal.
		outcome, err = a.dispatchUsageAttempt(ctx, job, adapter, req, sink)
	}
	var usageErr *usageLogError
	if req.Purpose == "" && ctx.Err() == nil && !errors.As(err, &usageErr) && !job.policySuspended && job.handoff == handoffRejected {
		return a.dispatchUsageAttempt(ctx, job, adapter, req, sink)
	}
	return outcome, err
}

func (a *Authority) checkChildProviderInput(ctx context.Context, job *dispatchJob, preparingContext bool, decisionPoint string) error {
	if err := a.checkChildWakeDispatch(ctx, job, decisionPoint); err != nil {
		return err
	}
	// Context preparation only summarizes delivered cohorts. A preparing
	// tool-boundary claim is visible only to the outer request.
	if preparingContext {
		return nil
	}
	return a.checkChildBoundaryInput(ctx, job, decisionPoint)
}

func (a *Authority) checkChildBoundaryInput(ctx context.Context, job *dispatchJob, decisionPoint string) error {
	first := a.firstAutomaticClaim(job.inboxBoundaryItems, job.inboxBoundaryBatch)
	if first == "" {
		return nil
	}
	holds := a.childHolds()
	if holds == nil {
		return nil
	}
	conversation, operation := job.op.conversationID, job.op.operationID
	id, state, held, err := holds.HoldGoalChildConversation(ctx, conversation)
	if !held && err == nil {
		return nil
	}
	if !held {
		state = ""
	}
	target := currentOrdinaryTarget(a, job)
	coord := seam.AttachmentCoordinate{ConversationID: conversation}
	if job.cmd.Origin != nil {
		coord = job.cmd.Origin.AttachmentCoordinate
	}
	a.waitForGoal(holds, conversation, id, state)
	a.showGoalHeld(ctx, coord, id, state, first)
	log := a.logWith(operation, job.op.traceID)
	log.Info("message: automatic child boundary input held", "receipt", true, "conversation_id", conversation,
		"goal_id", id, "goal_state", state, "item_id", first, "attempt_id", job.currentUsageAttemptID,
		"decision_point", decisionPoint, "cause", err)

	// Inbox claims are kept as one working turn. Return the exact batch through
	// the normal settlement port, then claim only direct input into its place.
	store, inboxOK := a.store.(seam.InboxStore)
	scoped, scopedOK := a.store.(seam.InboxScopedTurnStore)
	working := job.working
	if !inboxOK || !scopedOK || !hasClaimedBoundary(working, job.inboxBoundaryItems) {
		job.childWakeDeferred = true
		return seam.GoalNotActiveHold(id, state)
	}
	if err := store.FinishInbox(context.WithoutCancel(ctx), job.inboxBoundaryItems, operation, seam.InboxStatePending, seam.CauseGoalNotActive); err != nil {
		job.childWakeDeferred = true
		return err
	}
	working.Turns = working.Turns[:len(working.Turns)-1]
	working.Revision--
	job.inboxBoundaryItems, job.inboxBoundaryBatch, job.inboxBoundaryHumanInput = nil, nil, ""
	batch, err := scoped.PrepareInboxTurnScoped(ctx, target, working.Revision, seam.InboxScopeDirectOperator)
	if err = a.retainInboxBoundary(job, working, batch, err); err != nil {
		return err
	}
	return errChildBoundaryRescoped
}

func hasClaimedBoundary(working *seam.WorkingTurnSequence, ids []seam.OpaqueID) bool {
	if working == nil || len(working.Turns) == 0 {
		return false
	}
	last := working.Turns[len(working.Turns)-1]
	if last.Sequence != working.Revision || len(last.ControlLinks) != len(ids) {
		return false
	}
	for i, id := range ids {
		if last.ControlLinks[i].InboxItemID != id {
			return false
		}
	}
	return true
}
