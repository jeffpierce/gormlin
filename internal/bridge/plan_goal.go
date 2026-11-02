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

func (m planGoalMaker) CreateGoal(ctx context.Context, in plan.GoalFromPlan) (string, error) {
	if m.deps.GoalAuthority == nil || m.deps.Endpoint == nil || m.deps.Conversations == nil {
		return "", fmt.Errorf("persistent goals are unavailable on this host")
	}
	endpoint := *m.deps.Endpoint
	conversationID := seam.OpaqueID(in.ConversationID)
	reader, ok := m.deps.Conversations.(interface {
		ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
	})
	if !ok {
		return "", fmt.Errorf("the conversation catalog cannot name this conversation's coordinate")
	}
	coordinate, err := reader.ReadConversationCoordinate(ctx, conversationID)
	if err != nil {
		return "", fmt.Errorf("read conversation %s: %w", in.ConversationID, err)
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
	receipt, err := m.deps.GoalAuthority.ApplyGoal(ctx, command, caller)
	if err != nil && receipt.ReceiptID == "" {
		return "", err
	}
	if err != nil {
		m.log.Warn("plan goal saved with follow-up failure", "module", "plan", "goal_id", receipt.GoalID, "cause", err.Error())
	}
	return string(receipt.GoalID), nil
}
