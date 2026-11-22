package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logAgentGoalTier records, for a turn under a goal the agent set itself, the
// access mode the goal was checked against and the one this turn runs under.
// The turn's mode always comes from the operator's conversation/agent setting
// (send.go resolves it at admission); the goal never supplies one. A wider
// mode now means the operator widened the conversation after the goal was set.
func logAgentGoalTier(op *opState, snapshot seam.GoalExecutionSnapshot, log *slog.Logger) {
	receipt := snapshot.ActivationReceipt
	if op == nil || log == nil || receipt == nil || receipt.Action != seam.GoalCreate || receipt.AgentAuthority == nil {
		return
	}
	set, now := receipt.AgentAuthority.PermissionTier, op.permissionTier.Tier
	decision := "same_access_mode"
	if tierRank(now) > tierRank(set) {
		decision = "operator_widened_access_mode"
	} else if tierRank(now) < tierRank(set) {
		decision = "operator_narrowed_access_mode"
	}
	log.Info("message: agent-set goal turn access mode", "receipt", true, "decision_point", "agent_goal_tier", "goal_id", snapshot.GoalID,
		"goal_revision", snapshot.GoalRevision, "work_role", snapshot.WorkRole, "set_by_agent", receipt.AgentAuthority.StandingAgentID,
		"goal_set_tier", set, "turn_tier", now, "turn_tier_source", op.permissionTier.Source, "decision", decision)
}

func tierRank(t seam.PermissionTier) int {
	switch t {
	case seam.PermissionTierPlan:
		return 1
	case seam.PermissionTierProject:
		return 2
	case seam.PermissionTierFull:
		return 3
	}
	return 0
}
