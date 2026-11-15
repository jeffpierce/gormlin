package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func TestStandingAgentPermissionDefault(t *testing.T) {
	cfg := Defaults()
	plan := seam.PermissionTierPlan
	edit := seam.StandingAgentPermissionTierEdit{StandingAgentID: "agent:worker:main", Tier: &plan}
	cmd := seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{StandingAgentPermissionTier: &edit}}
	updated, err := applyPatch(cfg, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.StandingAgentPermissionTiers) != 0 {
		t.Fatal("source config mutated")
	}
	if configPatchCount(cmd.Patch) != 1 {
		t.Fatal("patch not counted")
	}
	resolve := func(c Config, conversation, agent string) seam.ResolvedPermissionTier {
		t.Helper()
		got, err := seam.ResolveConfiguredPermissionTier(generalSettings(c), seam.OpaqueID(conversation), seam.OpaqueID(agent), seam.ConfigRevisionInt(9))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := resolve(updated, "conversation", "agent:worker:main")
	if got.Tier != plan || got.Source != seam.PermissionTierSourceStandingAgent || got.ConfigRevision.String() != seam.ConfigRevisionInt(9).String() {
		t.Fatalf("agent resolution %+v", got)
	}
	if got := resolve(updated, "conversation", "other"); got.Tier != seam.PermissionTierFull || got.Source != seam.PermissionTierSourceAdminDefault {
		t.Fatalf("cross-agent leak %+v", got)
	}
	updated.ConversationPermissionTiers = map[string]seam.PermissionTier{"conversation": seam.PermissionTierProject}
	if got := resolve(updated, "conversation", "agent:worker:main"); got.Tier != seam.PermissionTierProject || got.Source != seam.PermissionTierSourceConversation {
		t.Fatalf("conversation precedence %+v", got)
	}
	edit.Tier = nil
	cleared, err := applyPatch(updated, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolve(cleared, "other", "agent:worker:main"); got.Tier != seam.PermissionTierFull {
		t.Fatalf("clear %+v", got)
	}
	if updated.StandingAgentPermissionTiers["agent:worker:main"] != plan {
		t.Fatal("clear mutated previous snapshot")
	}
	cmd.Source = "agent"
	if _, err := applyPatch(updated, cmd); err == nil {
		t.Fatal("agent source changed operator default")
	}
	for _, id := range []string{"", "*", "agent:*", " agent:worker:main"} {
		cmd.Source = "admin"
		edit.StandingAgentID = seam.OpaqueID(id)
		if _, err := applyPatch(updated, cmd); err == nil {
			t.Fatalf("accepted inexact id %q", id)
		}
	}
	for _, key := range []string{"standing_agent_permission_tiers", "standingAgentPermissionTiers", "StandingAgentPermissionTiers"} {
		file := decodeFileConfig([]byte(`{"` + key + `":{"agent:worker:main":"project"}}`))
		if len(file.issues) != 0 {
			t.Fatalf("file decode %v", file.issues)
		}
		from := map[string]string{}
		if err := applyAuthorityFileFields(&cfg, from, file.authorityFileFields); err != nil {
			t.Fatal(err)
		}
		if got := resolve(cfg, "", "agent:worker:main"); got.Tier != seam.PermissionTierProject {
			t.Fatalf("file %s %+v", key, got)
		}
	}
	invalid := map[string]seam.PermissionTier{"agent:worker:main": "unknown"}
	if err := applyStandingAgentTierFile(&cfg, map[string]string{}, &invalid); err == nil {
		t.Fatal("invalid file tier accepted")
	}
	t.Log("Observed operator patch, exact agent isolation, conversation > agent > Admin, clear, immutable snapshots, agent-source rejection, watched-file aliases and invalid-tier refusal.")
}
