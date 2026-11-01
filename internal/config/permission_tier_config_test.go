package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPermissionTierConfigCommandAndWatchedFile(t *testing.T) {
	cfg := Defaults()
	if cfg.DefaultPermissionTier != seam.PermissionTierFull {
		t.Fatalf("default tier=%q, want full", cfg.DefaultPermissionTier)
	}
	conversationTier := seam.PermissionTierProject
	patch := seam.ConfigPatch{ConversationPermissionTier: &seam.ConversationPermissionTierEdit{
		ConversationID: "conversation", Tier: &conversationTier}}
	if got := configPatchCount(patch); got != 1 {
		t.Fatalf("conversation-tier patch count=%d", got)
	}
	updated, err := applyPatch(cfg, seam.ConfigApplyCommand{Source: "admin", Patch: patch})
	if err != nil {
		t.Fatal(err)
	}
	resolved, _ := seam.ResolvePermissionTier(updated.ConversationPermissionTiers["conversation"], "", updated.DefaultPermissionTier, seam.ConfigRevisionInt(4))
	if resolved.Tier != seam.PermissionTierProject || resolved.Source != seam.PermissionTierSourceConversation {
		t.Fatalf("resolved conversation tier=%+v", resolved)
	}
	clear, err := applyPatch(updated, seam.ConfigApplyCommand{Source: "composer", Patch: seam.ConfigPatch{
		ConversationPermissionTier: &seam.ConversationPermissionTierEdit{ConversationID: "conversation"}}})
	if err != nil || len(clear.ConversationPermissionTiers) != 0 {
		t.Fatalf("clear conversation tier map=%v err=%v", clear.ConversationPermissionTiers, err)
	}
	adminTier := seam.PermissionTierPlan
	updated, err = applyPatch(clear, seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{
		DefaultPermissionTier: &adminTier}}})
	if err != nil || updated.DefaultPermissionTier != seam.PermissionTierPlan {
		t.Fatalf("Admin default tier=%q err=%v", updated.DefaultPermissionTier, err)
	}

	file := decodeFileConfig([]byte(`{"defaultPermissionTier":"project","conversationPermissionTiers":{"conversation":"plan"}}`))
	if len(file.issues) != 0 {
		t.Fatalf("watched-file tier fields had issues: %v", file.issues)
	}
	from := map[string]string{}
	if err := applyAuthorityFileFields(&cfg, from, file.authorityFileFields); err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultPermissionTier != seam.PermissionTierProject || cfg.ConversationPermissionTiers["conversation"] != seam.PermissionTierPlan {
		t.Fatalf("watched-file tiers were not applied: default=%q conversations=%v", cfg.DefaultPermissionTier, cfg.ConversationPermissionTiers)
	}
}
