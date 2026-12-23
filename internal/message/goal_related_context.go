package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) captureRelatedGoalContext(ctx context.Context, job *dispatchJob, log *slog.Logger) {
	if job == nil || job.op == nil || job.op.relatedGoalContextRead {
		return
	}
	job.op.relatedGoalContextRead = true
	if job.op.goalExecution != nil {
		return
	}
	if a.goals == nil {
		log.Warn("message: related goal context unavailable", "effect", "related goal context is left out of this turn", "decision_point", "related_goal_context", "reason", "goal_authority_unavailable")
		return
	}
	if job.cmd.Origin == nil {
		log.Warn("message: related goal context unavailable", "effect", "related goal context is left out of this turn", "decision_point", "related_goal_context", "reason", "accepted_endpoint_unavailable")
		return
	}
	principal := job.cmd.Origin.Endpoint.PrincipalID
	cmd := job.cmd
	target := seam.ConversationCoordinate{ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID,
		HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration}
	if target.ConversationID == "" || target.StandingAgentID == "" || target.HeadID == "" || target.Generation < 0 {
		log.Warn("message: related goal context unavailable", "effect", "related goal context is left out of this turn", "decision_point", "related_goal_context", "reason", "accepted_scope_incomplete")
		return
	}
	items, err := readRelatedGoals(ctx, a.goals, principal, target, time.Now().UTC())
	if err != nil {
		log.Warn("message: related goal context unavailable", "effect", "related goal context is left out of this turn", "decision_point", "related_goal_context", "stage", "goal_read_or_pagination", "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		return
	}
	job.op.relatedGoalContext = items
	log.Info("message: related goal context captured", "decision_point", "related_goal_context", "conversation_id", target.ConversationID, "goal_count", len(items))
	for _, item := range items {
		log.Info("message: related goal reference", "decision_point", "related_goal_context", "goal_id", item.GoalID, "goal_revision", item.Revision, "state", item.State)
	}
}

func cloneRelatedGoalContexts(items []seam.GoalReferenceContext) []seam.GoalReferenceContext {
	if items == nil {
		return nil
	}
	cloned := make([]seam.GoalReferenceContext, len(items))
	for i, item := range items {
		item.Spec = cloneGoalSpec(item.Spec)
		item.Blocker = cloneGoalBlocker(item.Blocker)
		cloned[i] = item
	}
	return cloned
}

func readRelatedGoals(ctx context.Context, authority seam.GoalAuthority, principal seam.OpaqueID,
	target seam.ConversationCoordinate, observedAt time.Time) ([]seam.GoalReferenceContext, error) {
	if authority == nil || target.ConversationID == "" || target.StandingAgentID == "" {
		return nil, nil
	}
	query := seam.GoalReadQuery{PrincipalID: principal, StandingAgentID: target.StandingAgentID, Limit: 100,
		Projection: seam.GoalReadCurrent, ConversationID: target.ConversationID, ExcludeCompleted: true}
	seenCursors := make(map[string]struct{})
	seenGoals := make(map[seam.OpaqueID]struct{})
	var result []seam.GoalReferenceContext
	for {
		page, err := authority.ReadGoal(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("read goal page: %w", err)
		}
		for _, goal := range page.Goals {
			if goal.State == seam.GoalCompleted || goal.State == seam.GoalStopped ||
				goal.Target.StandingAgentID != target.StandingAgentID || goal.Target.Current != target {
				continue
			}
			if _, duplicate := seenGoals[goal.GoalID]; duplicate {
				continue
			}
			seenGoals[goal.GoalID] = struct{}{}
			result = append(result, seam.GoalReferenceContext{GoalID: goal.GoalID, Revision: goal.Revision, State: goal.State,
				Spec: cloneGoalSpec(goal.Spec), Blocker: cloneGoalBlocker(goal.Blocker), CurrentTarget: goal.Target.Current, ObservedAt: observedAt})
		}
		if page.NextCursor == "" {
			return result, nil
		}
		if _, repeated := seenCursors[page.NextCursor]; repeated {
			return nil, fmt.Errorf("goal authority repeated read cursor during pagination")
		}
		seenCursors[page.NextCursor] = struct{}{}
		query.Cursor = page.NextCursor
	}
}

func cloneGoalSpec(spec seam.GoalSpec) seam.GoalSpec {
	spec.CompletionCriteria = append([]string(nil), spec.CompletionCriteria...)
	spec.Constraints = append([]string(nil), spec.Constraints...)
	spec.Permissions = append([]string(nil), spec.Permissions...)
	spec.Budgets = append([]seam.GoalBudget(nil), spec.Budgets...)
	spec.Steps = append([]seam.GoalStep(nil), spec.Steps...)
	spec.Target.SuccessorLinks = append([]seam.GoalTargetSuccessor(nil), spec.Target.SuccessorLinks...)
	return spec
}

func cloneGoalBlocker(blocker *seam.GoalBlocker) *seam.GoalBlocker {
	if blocker == nil {
		return nil
	}
	copy := *blocker
	copy.MissingCoverage = append([]string(nil), blocker.MissingCoverage...)
	return &copy
}
