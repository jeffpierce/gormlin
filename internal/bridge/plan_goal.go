package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// planGoalMaker creates the one goal an approved plan makes, through the same
// revisioned goal owner the Goals page uses. The operator's approval is the
// direct human request; the command id is derived from the plan tool call so a
// repeated approval names the same command.
type planGoalMaker struct {
	deps Deps
	log  *slog.Logger
}

func (m planGoalMaker) CreateGoal(ctx context.Context, in plan.GoalFromPlan) (plan.GoalCreated, error) {
	if m.deps.GoalAuthority == nil || m.deps.Endpoint == nil || m.deps.Conversations == nil {
		return plan.GoalCreated{}, fmt.Errorf("persistent goals are unavailable on this host")
	}
	endpoint := *m.deps.Endpoint
	conversationID := seam.OpaqueID(in.ConversationID)
	reader, ok := m.deps.Conversations.(interface {
		ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
	})
	if !ok {
		return plan.GoalCreated{}, fmt.Errorf("the conversation catalog cannot name this conversation's coordinate")
	}
	coordinate, err := reader.ReadConversationCoordinate(ctx, conversationID)
	if err != nil {
		return plan.GoalCreated{}, fmt.Errorf("read conversation %s: %w", in.ConversationID, err)
	}
	target := newGoalTarget(endpoint.PrincipalID, coordinate.StandingAgentID, coordinate)
	raw, _ := json.Marshal([]string{"plan-goal-v1", in.ConversationID, in.ToolCallID})
	sum := sha256.Sum256(raw)
	command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(hex.EncodeToString(sum[:])), Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: in.Objective, Steps: in.Steps, Target: target,
			CompletionCriteria: []string{"The objective is met and the work is verified; finish with an explicit completion and a result summary. Every step done does not complete the goal by itself."},
			Constraints:        []string{"Follow the operator-approved plan (delivered in the conversation) and keep the steps current with goal progress."}}}
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, SourceConversationID: conversationID,
		DirectHumanRequest: true, DeferKickoff: true}
	earlier, err := m.liveGoals(ctx, endpoint.PrincipalID, coordinate)
	if err != nil {
		return plan.GoalCreated{}, fmt.Errorf("read the conversation's goals: %w", err)
	}
	receipt, err := m.deps.GoalAuthority.ApplyGoal(ctx, command, caller)
	if err != nil && receipt.ReceiptID == "" {
		return plan.GoalCreated{}, err
	}
	if err != nil {
		m.log.Warn("plan goal saved with follow-up failure", "module", "plan", "goal_id", receipt.GoalID, "cause", err.Error())
	}
	created := plan.GoalCreated{GoalID: string(receipt.GoalID)}
	// The new goal exists; now the conversation's earlier goals stop, each with
	// its normal receipt and a reason naming this plan and the new goal.
	for _, old := range earlier {
		if old.GoalID == receipt.GoalID {
			continue
		}
		stop := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalStop, GoalID: old.GoalID, GoalRevision: old.Revision,
			Reason: fmt.Sprintf("superseded by plan %s; new goal %s", in.ToolCallID, receipt.GoalID)}
		stopReceipt, stopErr := m.deps.GoalAuthority.ApplyGoal(ctx, stop, caller)
		if stopErr != nil && stopReceipt.ReceiptID == "" {
			m.log.Warn("plan could not stop the goal it replaces", "module", "plan", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID,
				"old_goal_id", old.GoalID, "new_goal_id", receipt.GoalID, "cause", stopErr.Error())
			return created, fmt.Errorf("the new goal %s exists but the earlier goal %s could not be stopped: %w", receipt.GoalID, old.GoalID, stopErr)
		}
		created.Replaced = append(created.Replaced, seam.ReplacedGoal{GoalID: string(old.GoalID), Objective: old.Spec.Objective})
		m.log.Info("plan replaced the conversation's goal", "module", "plan", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID,
			"old_goal_id", old.GoalID, "old_state", old.State, "stop_receipt_id", stopReceipt.ReceiptID, "new_goal_id", receipt.GoalID)
	}
	return created, nil
}

// liveGoals lists the conversation's goals that are not completed or stopped.
func (m planGoalMaker) liveGoals(ctx context.Context, principal seam.OpaqueID, coordinate seam.ConversationCoordinate) ([]seam.GoalView, error) {
	reply, err := m.deps.GoalAuthority.ReadGoal(ctx, seam.GoalReadQuery{PrincipalID: principal, StandingAgentID: coordinate.StandingAgentID,
		ConversationID: coordinate.ConversationID, ExcludeCompleted: true, Projection: seam.GoalReadCurrent, Limit: 50})
	if err != nil {
		return nil, err
	}
	var out []seam.GoalView
	for _, g := range reply.Goals {
		if g.State != seam.GoalStopped && g.State != seam.GoalCompleted {
			out = append(out, g)
		}
	}
	return out, nil
}
