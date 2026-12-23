package tools

import "github.com/jeffpierce/gormlin/internal/seam"

// TierCanReach reports whether a permission tier can admit a family/action
// pair at all, before any call names a resource: the reach of tierDecision.
// Project-tier workspace writes and exec are reachable, because the tier gate
// still checks each real call's target against the workspace. The agent goal
// tool uses it so a goal an agent sets cannot name an action its conversation's
// access mode never allows.
func TierCanReach(tier seam.PermissionTier, family, action string) (bool, string) {
	class := ActionClass(family, action)
	switch tier {
	case seam.PermissionTierFull:
		return true, "full tier allows all host tool actions"
	case seam.PermissionTierPlan:
		if family == "spawn_agent" && action == "spawn" {
			return true, "plan can start a helper with the same saved read-only ceiling"
		}
		if class == ActionRead || family == "browser" && action == "batch" {
			return true, "plan tier allows read actions"
		}
		return false, "plan tier allows only read actions"
	case seam.PermissionTierProject:
		switch {
		case class == ActionRead:
			return true, "project tier allows read actions"
		case class == ActionWorkspaceWrite:
			return true, "project tier allows workspace writes inside this conversation's workspace"
		case family == ComputerUseFamily:
			return false, "project tier does not allow computer_use"
		case family == "spawn_agent" && action == "spawn":
			return true, "project can start a helper with its saved ceiling"
		case family == "dag" && action == "spec_submit":
			return true, "project can submit a run with a saved ceiling for every worker"
		default:
			return true, "project tier allows this external action"
		}
	}
	return false, "permission tier is missing or invalid"
}

// AcceptedTierCanReach additionally checks the durable grant required before
// lower-tier work may delegate. A goal can advertise only reachable actions
// for the turn that actually sets it.
func AcceptedTierCanReach(exec ExecutionContext, family, action string) (bool, string) {
	tier := exec.PermissionTier.Tier
	if tier != seam.PermissionTierFull && ((family == "spawn_agent" && action == "spawn") ||
		(family == "dag" && action == "spec_submit")) && !hasAcceptedDelegation(exec, tier) {
		return false, subagentTierPending
	}
	return TierCanReach(tier, family, action)
}

func hasAcceptedDelegation(exec ExecutionContext, tier seam.PermissionTier) bool {
	grant := exec.OperatorGrant
	return grant.Valid() && grant.PermissionCeiling == tier
}
