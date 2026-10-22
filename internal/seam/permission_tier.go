package seam

// PermissionTier is the host-enforced permission level frozen for one turn.
// It describes Gormlin's tool gate, not operating-system isolation.
type PermissionTier string

const (
	PermissionTierPlan    PermissionTier = "plan"
	PermissionTierProject PermissionTier = "project"
	PermissionTierFull    PermissionTier = "full"
)

func (t PermissionTier) Valid() bool {
	switch t {
	case PermissionTierPlan, PermissionTierProject, PermissionTierFull:
		return true
	default:
		return false
	}
}

// PermissionTierSource names the authority that supplied one resolved tier.
type PermissionTierSource string

const (
	PermissionTierSourceConversation  PermissionTierSource = "conversation"
	PermissionTierSourceStandingAgent PermissionTierSource = "standing_agent"
	PermissionTierSourceAdminDefault  PermissionTierSource = "admin_default"
	PermissionTierSourceFallback      PermissionTierSource = "fallback"
)

// ResolvedPermissionTier is immutable acceptance evidence. ConfigRevision is
// the exact configuration snapshot used to resolve it.
type ResolvedPermissionTier struct {
	Tier           PermissionTier       `json:"tier"`
	Source         PermissionTierSource `json:"source"`
	ConfigRevision ConfigRevision       `json:"config_revision"`
}

// ResolvePermissionTier applies the shared source order. Empty agent and
// conversation selections mean no override; validated config supplies the
// Admin default, with full retained for legacy or absent snapshots.
func ResolvePermissionTier(conversation, standingAgent, adminDefault PermissionTier, revision ConfigRevision) ResolvedPermissionTier {
	for _, candidate := range []struct {
		tier   PermissionTier
		source PermissionTierSource
	}{
		{conversation, PermissionTierSourceConversation},
		{standingAgent, PermissionTierSourceStandingAgent},
		{adminDefault, PermissionTierSourceAdminDefault},
	} {
		if candidate.tier != "" {
			return ResolvedPermissionTier{Tier: candidate.tier, Source: candidate.source, ConfigRevision: revision}
		}
	}
	return ResolvedPermissionTier{Tier: PermissionTierFull, Source: PermissionTierSourceFallback, ConfigRevision: revision}
}

// ClonePermissionTierMap detaches mutable tier selection maps at config seams.
func ClonePermissionTierMap(values map[string]PermissionTier) map[string]PermissionTier {
	if values == nil {
		return nil
	}
	out := make(map[string]PermissionTier, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

// ConversationPermissionTierEdit changes one conversation's explicit
// selection. A nil Tier clears the override and restores normal resolution.
type ConversationPermissionTierEdit struct {
	ConversationID OpaqueID        `json:"conversation_id"`
	Tier           *PermissionTier `json:"tier,omitempty"`
}
