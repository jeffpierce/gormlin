package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func effectiveDefaultPermissionTier(tier seam.PermissionTier) seam.PermissionTier {
	if tier.Valid() {
		return tier
	}
	return seam.PermissionTierFull
}

func validatePermissionTiers(c Config) error {
	if !c.DefaultPermissionTier.Valid() {
		return &FieldError{Field: "DefaultPermissionTier", Reason: "must be plan, project, or full"}
	}
	for conversation, tier := range c.ConversationPermissionTiers {
		if strings.TrimSpace(conversation) == "" || !tier.Valid() {
			return &FieldError{Field: "ConversationPermissionTiers", Reason: "each entry needs a conversation id and a plan, project, or full tier"}
		}
	}
	return nil
}

func applyConversationPermissionTier(c Config, edit seam.ConversationPermissionTierEdit) (Config, error) {
	conversation := strings.TrimSpace(string(edit.ConversationID))
	if conversation == "" {
		return Config{}, invalidPolicy("A conversation permission-tier edit must name one conversation.")
	}
	if edit.Tier != nil && !edit.Tier.Valid() {
		return Config{}, invalidPolicy("Choose plan, project, or full for this conversation.")
	}
	if c.ConversationPermissionTiers == nil {
		c.ConversationPermissionTiers = make(map[string]seam.PermissionTier)
	}
	if edit.Tier == nil {
		delete(c.ConversationPermissionTiers, conversation)
	} else {
		c.ConversationPermissionTiers[conversation] = *edit.Tier
	}
	return c, nil
}

func applyPermissionTierFileFields(c *Config, from map[string]string, defaultTier *seam.PermissionTier, conversationTiers *map[string]seam.PermissionTier) error {
	if defaultTier != nil {
		if !defaultTier.Valid() {
			return &FieldError{Field: "defaultPermissionTier", Reason: "must be plan, project, or full"}
		}
		c.DefaultPermissionTier = *defaultTier
		from["DefaultPermissionTier"] = "file"
	}
	if conversationTiers != nil {
		c.ConversationPermissionTiers = seam.ClonePermissionTierMap(*conversationTiers)
		if err := validatePermissionTiers(*c); err != nil {
			return err
		}
		from["ConversationPermissionTiers"] = "file"
	}
	return nil
}
