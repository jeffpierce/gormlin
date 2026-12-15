package seam

import "testing"

func TestOperatorGrantCannotWiden(t *testing.T) {
	for _, pair := range []struct{ a, b, want PermissionTier }{
		{PermissionTierPlan, PermissionTierFull, PermissionTierPlan},
		{PermissionTierProject, PermissionTierFull, PermissionTierProject},
		{PermissionTierProject, PermissionTierPlan, PermissionTierPlan},
	} {
		got, err := NarrowPermissionTier(pair.a, pair.b)
		if err != nil || got != pair.want {
			t.Fatalf("%q and %q: got %q, %v", pair.a, pair.b, got, err)
		}
	}
	if _, err := NarrowPermissionTier("", PermissionTierFull); err == nil {
		t.Fatal("missing tier authorized")
	}
	snapshot := OperatorGrantSnapshot{PrincipalID: "p", ConversationID: "c", StandingAgentID: "a",
		PermissionTier: ResolvedPermissionTier{Tier: PermissionTierProject, ConfigRevision: ConfigRevisionInt(1)}, PermissionCeiling: PermissionTierPlan}
	if !snapshot.Valid() {
		t.Fatal("narrow snapshot refused")
	}
	snapshot.PermissionCeiling = PermissionTierFull
	if snapshot.Valid() {
		t.Fatal("snapshot widened past its original tier")
	}
}
