package message

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// checkWokenChildDispatch runs after provider preparation and policy admission,
// before attributing the attempt and calling the adapter. The first inbox check only authorized a claim, not a send.
func (a *Authority) checkWokenChildDispatch(ctx context.Context, job *dispatchJob) *seam.TypedError {
	if a.goalChildHolds == nil {
		return nil
	}
	woken := a.wokenStartItems(job)
	if len(woken) == 0 {
		return nil
	}
	conversation, operation := job.op.conversationID, job.op.operationID
	budgets, ok := a.goalExecutions.(seam.GoalChildBudgetAuthority)
	var owners []seam.OpaqueID
	var err error
	if ok {
		owners, err = budgets.GoalChildConversationGoals(ctx, conversation)
		if err == nil && !job.segmentProviderEffect {
			err = budgets.CheckGoalChildBudget(ctx, owners, conversation, operation, "before_dispatch")
		}
	}
	goal, state, held, holdErr := a.goalChildHolds.HoldGoalChildConversation(ctx, conversation)
	err = errors.Join(err, holdErr)
	if err != nil || held {
		return a.deferWokenChild(ctx, job, goal, state, woken, err)
	}
	if goal == "" || seam.GoalEnded(state) {
		return nil
	}
	if !ok {
		return a.deferWokenChild(ctx, job, goal, "", woken, errors.New("goal child budget authority unavailable"))
	}
	if !slices.Contains(owners, goal) {
		return a.deferWokenChild(ctx, job, goal, "", woken, errors.New("goal child ownership changed during admission"))
	}
	if a.usageStore == nil {
		return a.deferWokenChild(ctx, job, goal, "", woken, errors.New("usage store unavailable"))
	}
	var uncovered []seam.OpaqueID
	for _, owner := range owners {
		if (job.op.goalExecution == nil || job.op.goalExecution.GoalID != owner) && !slices.Contains(job.op.goalUnallocated, owner) {
			uncovered = append(uncovered, owner)
		}
	}
	if len(uncovered) > 0 {
		job.op.goalUnallocated = append(job.op.goalUnallocated, uncovered...)
		job.op.goalUnallocatedReason = "child_goal_capture_unavailable"
		a.logWith(operation, job.op.traceID).Warn("message: woken child capture requires unallocated usage",
			"receipt", true, "conversation_id", conversation, "goal_ids", uncovered, "reason", job.op.goalUnallocatedReason, "capture_reason", job.op.goalCaptureReason, "cause", job.op.goalCaptureErr)
	}
	return nil
}

// A policy checkpoint restores claimed IDs but the command's transient batch
// is omitted from its JSON. Re-read those exact items before a restored send.
func (a *Authority) wokenStartItems(job *dispatchJob) []seam.InboxItem {
	ids := job.op.inboxStartItems
	if len(ids) == 0 {
		return nil
	}
	if len(job.cmd.InboxBatch) > 0 {
		return wokenInboxItems(job.cmd.InboxBatch)
	}
	reader, ok := a.store.(interface {
		ReadInboxItem(seam.OpaqueID) (seam.InboxItem, bool)
	})
	var items []seam.InboxItem
	for _, id := range ids {
		if ok {
			if item, found := reader.ReadInboxItem(id); found {
				items = append(items, item)
				continue
			}
		}
		// Without authorship evidence, preserve the claim as automatic work.
		items = append(items, seam.InboxItem{ItemID: id, Origin: seam.InboxOriginWake})
	}
	return wokenInboxItems(items)
}

func (a *Authority) deferWokenChild(ctx context.Context, job *dispatchJob, goal seam.OpaqueID, state seam.GoalState, woken []seam.InboxItem, cause error) *seam.TypedError {
	coord := seam.AttachmentCoordinate{ConversationID: job.op.conversationID}
	if job.cmd.Origin != nil {
		coord = job.cmd.Origin.AttachmentCoordinate
	}
	if cause != nil {
		state = ""
		job.retryHeldChild = true
	}
	a.showGoalHeld(ctx, coord, goal, state, woken, cause)
	hold := seam.GoalNotActiveHold(goal, state)
	hold.Message = seam.GoalChildHeldMessage(state)
	return &hold
}

func (a *Authority) observeWokenChildEnd(job *dispatchJob) {
	budgets, ok := a.goalExecutions.(seam.GoalChildBudgetAuthority)
	if !ok || !job.segmentProviderEffect {
		return
	}
	role, _, _ := goalWorkAttribution(job.cmd.Origin)
	owners := job.op.goalUnallocated
	if goal := job.op.goalExecution; goal != nil && goal.WorkRole == "delegated" && role == "primary" {
		if !slices.Contains(owners, goal.GoalID) {
			owners = append(slices.Clone(owners), goal.GoalID)
		}
	}
	if len(owners) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := budgets.CheckGoalChildBudget(ctx, owners, job.op.conversationID, job.op.operationID, "turn_end"); err != nil {
		a.logWith(job.op.operationID, job.op.traceID).Warn("message: woken child terminal budget check failed",
			"receipt", true, "conversation_id", job.op.conversationID, "goal_ids", owners, "cause", err,
			"effect", "the next automatic turn checks the budget before sending")
	}
}
