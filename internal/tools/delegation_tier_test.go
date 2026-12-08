package tools

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDelegationRequiresProvenCapAtLowerTiers(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject} {
		resolved := seam.ResolvedPermissionTier{Tier: tier, ConfigRevision: seam.ConfigRevisionInt(1)}
		g := &seam.OperatorGrantSnapshot{PrincipalID: "p", ConversationID: "c", StandingAgentID: "a", PermissionTier: resolved, PermissionCeiling: tier}
		policy := TierPolicy{}
		origin := Origin{PermissionTier: resolved}
		ctx := WithExecutionContext(context.Background(), ExecutionContext{OperatorGrant: g, PermissionTier: resolved})
		if policy.Decide(context.Background(), origin, "spawn_agent", "spawn", Resource{}).Allow {
			t.Fatal("unqualified spawn was allowed")
		}
		if !policy.Decide(ctx, origin, "spawn_agent", "spawn", Resource{}).Allow {
			t.Fatalf("%s could not start a capped helper", tier)
		}
		if got := policy.Decide(ctx, origin, "dag", "spec_submit", Resource{}).Allow; got != (tier == seam.PermissionTierProject) {
			t.Fatalf("%s DAG allowance = %t", tier, got)
		}
	}
}
