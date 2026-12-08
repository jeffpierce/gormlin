package seam

import (
	"fmt"
	"slices"
)

// OperatorGrantSnapshot is host-owned admission evidence. Keep it out of
// operator-facing wire projections, provider payloads, and diagnostics.
type OperatorGrantSnapshot struct {
	PrincipalID            OpaqueID                    `json:"principal_id"`
	ConversationID         OpaqueID                    `json:"conversation_id"`
	StandingAgentID        OpaqueID                    `json:"standing_agent_id"`
	PermissionTier         ResolvedPermissionTier      `json:"permission_tier"`
	WorkerConstraints      []OperatorWorkerConstraint  `json:"worker_constraints,omitempty"`
	PermissionCeiling      PermissionTier              `json:"permission_ceiling"`
	ExecutionWorkspaceRoot string                      `json:"execution_workspace_root,omitempty"`
	WorkspaceRoot          string                      `json:"workspace_root,omitempty"`
	SecurityRules          []PermissionRule            `json:"security_rules,omitempty"`
	ConversationGrantEpoch OpaqueID                    `json:"conversation_grant_epoch,omitempty"`
	ConversationGrants     []OperatorConversationGrant `json:"conversation_grants,omitempty"`
}

// OperatorWorkerConstraint records an intermediate owner so revoking its
// configured tier is still visible to already-admitted descendants.
type OperatorWorkerConstraint struct {
	ConversationID  OpaqueID       `json:"conversation_id"`
	StandingAgentID OpaqueID       `json:"standing_agent_id"`
	Ceiling         PermissionTier `json:"ceiling"`
}

type OperatorConversationGrant struct {
	ID      OpaqueID `json:"id"`
	Subject string   `json:"subject"`
	Scope   string   `json:"scope"`
}

func (g *OperatorGrantSnapshot) Valid() bool {
	if g == nil || g.PrincipalID == "" || g.ConversationID == "" || g.StandingAgentID == "" || g.PermissionTier.ConfigRevision.IsZero() {
		return false
	}
	ceiling, err := NarrowPermissionTier(g.PermissionTier.Tier, g.PermissionCeiling)
	if err != nil || ceiling != g.PermissionCeiling {
		return false
	}
	for _, worker := range g.WorkerConstraints {
		limit, err := NarrowPermissionTier(worker.Ceiling, g.PermissionCeiling)
		if worker.ConversationID == "" || worker.StandingAgentID == "" || err != nil || limit != g.PermissionCeiling {
			return false
		}
	}
	return true
}

func (g *OperatorGrantSnapshot) Clone() *OperatorGrantSnapshot {
	if g == nil {
		return nil
	}
	copy := *g
	copy.WorkerConstraints = slices.Clone(g.WorkerConstraints)
	copy.SecurityRules = slices.Clone(g.SecurityRules)
	copy.ConversationGrants = slices.Clone(g.ConversationGrants)
	return &copy
}

// NarrowPermissionTier returns the more restrictive of two qualified tiers.
// Missing or unknown provenance is never treated as Full.
func NarrowPermissionTier(a, b PermissionTier) (PermissionTier, error) {
	if !a.Valid() || !b.Valid() {
		return "", fmt.Errorf("permission tier is missing or invalid")
	}
	if a == PermissionTierPlan || b == PermissionTierPlan {
		return PermissionTierPlan, nil
	}
	if a == PermissionTierProject || b == PermissionTierProject {
		return PermissionTierProject, nil
	}
	return PermissionTierFull, nil
}
