package message

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A claimed inbox batch can wait for provider preparation or a policy ruling.
// Recheck at the first paid effect, including a context preparation request.
func (a *Authority) checkChildWakeDispatch(ctx context.Context, job *dispatchJob, decisionPoint string) error {
	holds := a.childHolds()
	if holds == nil {
		return nil
	}
	first := a.firstAutomaticClaim(job.op.inboxStartItems, job.cmd.InboxBatch)
	if first == "" {
		return nil
	}
	conversation, operation := job.op.conversationID, job.op.operationID
	id, state, held, err := holds.HoldGoalChildConversation(ctx, conversation)
	// The budget was evaluated before attribution. At the effect marker only
	// reread the hold, so attribution cannot hide a concurrent Pause or Stop.
	if decisionPoint == "before_attribution" && !held && err == nil && id != "" && state != seam.GoalCompleted && !job.segmentProviderEffect {
		budgets, ok := a.goalExecutions.(seam.GoalChildWakeAuthority)
		switch {
		case a.usageStore == nil || !ok:
			err = errors.New("goal child usage accounting is unavailable")
		default:
			owners, budgetErr := budgets.GoalChildConversationGoals(conversation)
			if budgetErr == nil {
				budgetErr = budgets.CheckGoalChildBudget(ctx, owners, conversation, operation, "before_dispatch")
			}
			id, state, held, err = holds.HoldGoalChildConversation(ctx, conversation)
			err = errors.Join(err, budgetErr)
		}
	}
	if !held && err == nil {
		return nil
	}
	if err != nil && !held {
		state = ""
	}
	job.childWakeDeferred = true
	coord := seam.AttachmentCoordinate{ConversationID: conversation}
	if job.cmd.Origin != nil {
		coord = job.cmd.Origin.AttachmentCoordinate
	}
	a.waitForGoal(holds, conversation, id, state)
	a.showGoalHeld(ctx, coord, id, state, first)
	a.logWith(operation, job.op.traceID).Info("message: automatic child dispatch held", "receipt", true, "goal_id", id,
		"goal_state", state, "conversation_id", conversation, "item_id", first, "attempt_id", job.currentUsageAttemptID,
		"decision_point", decisionPoint, "cause", err)
	failure := seam.GoalNotActiveHold(id, state)
	failure.Message = goalChildHeldMessage(state)
	return failure
}

func (a *Authority) firstAutomaticClaim(ids []seam.OpaqueID, items []seam.InboxItem) seam.OpaqueID {
	if len(ids) == 0 {
		return ""
	}
	if len(items) != 0 {
		for _, item := range items {
			if !seam.InboxScopeDirectOperator.Takes(item) {
				return item.ItemID
			}
		}
		return ""
	}
	// On checkpoint restore only the exact claim IDs are retained.
	for _, id := range ids {
		if item, found := a.readInboxClaim(id); !found || !seam.InboxScopeDirectOperator.Takes(item) {
			return id
		}
	}
	return ""
}

func (a *Authority) readInboxClaim(id seam.OpaqueID) (seam.InboxItem, bool) {
	reader, ok := a.store.(interface {
		ReadInboxItem(seam.OpaqueID) (seam.InboxItem, bool)
	})
	if !ok {
		return seam.InboxItem{}, false
	}
	return reader.ReadInboxItem(id)
}

// Only a direct send or an entirely operator-authored inbox batch can proceed
// with unreadable child ownership. Mixed batches and review feedback cannot.
func (a *Authority) directOperatorInput(job *dispatchJob) bool {
	if a.firstAutomaticClaim(job.inboxBoundaryItems, job.inboxBoundaryBatch) != "" {
		return false
	}
	if len(job.cmd.InboxBatch) != 0 {
		return directOperatorBatch(job.cmd.InboxBatch)
	}
	if len(job.op.inboxStartItems) != 0 {
		var items []seam.InboxItem
		for _, id := range job.op.inboxStartItems {
			item, found := a.readInboxClaim(id)
			if !found {
				return false
			}
			items = append(items, item)
		}
		return directOperatorBatch(items)
	}
	origin := job.cmd.Origin
	return (origin == nil || origin.InboxOperator == nil) && seam.ProvenanceOf(origin).Kind == seam.TranscriptSourceHuman
}

func directOperatorBatch(items []seam.InboxItem) bool {
	human := false
	for _, item := range items {
		if !seam.InboxScopeDirectOperator.Takes(item) {
			return false
		}
		human = human || item.IsDirectOperatorInput()
	}
	return human
}

func (a *Authority) observeChildTurnBudget(job *dispatchJob) {
	budgets, ok := a.goalExecutions.(seam.GoalChildWakeAuthority)
	if !ok || !job.segmentProviderEffect {
		return
	}
	var ids []seam.OpaqueID
	var err error
	if role, _, _ := goalWorkAttribution(job.cmd.Origin); role == "primary" {
		ids, err = budgets.GoalChildConversationGoals(job.op.conversationID)
	}
	if goal := job.op.goalExecution; goal != nil && goal.WorkRole == "delegated" && !slices.Contains(ids, goal.GoalID) {
		ids = append(ids, goal.GoalID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err == nil && len(ids) > 0 {
		err = budgets.CheckGoalChildBudget(ctx, ids, job.op.conversationID, job.op.operationID, "turn_end")
	}
	if err != nil {
		a.logWith(job.op.operationID, job.op.traceID).Warn("message: child turn budget check failed", "receipt", true,
			"conversation_id", job.op.conversationID, "goal_ids", ids, "cause", err,
			"effect", "the next automatic turn checks the budget before sending")
	}
}

func (a *Authority) endUnsentChildAttempt(ctx context.Context, job *dispatchJob, id seam.OpaqueID, cause error) (seam.DispatchOutcome, error) {
	log := a.logWith(job.op.operationID, job.op.traceID)
	log.Warn("message: child provider request withheld", "receipt", true, "conversation_id", job.op.conversationID,
		"attempt_id", id, "cause", cause)
	result := seam.UsageAttemptResult{Outcome: string(seam.OutcomeHeld), Reason: typedCauseType(cause), FinishedAt: time.Now().UTC(), NoEffectQualified: true}
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := a.usageStore.FinishAttempt(capture, id, result); err != nil {
		log.Error("message: usage finalization failed", "attempt_id", id, "cause", err)
		cause = errors.Join(cause, asUsageLogFailure(fmt.Errorf("usage finalization: %w", err)))
	}
	started := false
	out := seam.DispatchOutcome{Started: &started}
	var typed seam.TypedError
	if errors.As(cause, &typed) {
		out.Failure = &typed
	}
	return out, cause
}
