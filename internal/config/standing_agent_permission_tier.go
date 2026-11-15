package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
)

func validateStandingAgentTiers(values map[string]seam.PermissionTier) error {
	for id, tier := range values {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id || strings.ContainsAny(id, "*?\r\n\t") || !tier.Valid() {
			return &FieldError{Field: "StandingAgentPermissionTiers", Reason: "each entry needs an exact standing agent id and a plan, project, or full tier"}
		}
	}
	return nil
}

func applyStandingAgentPermissionTier(c Config, source string, edit seam.StandingAgentPermissionTierEdit) (Config, error) {
	// This is operator-owned configuration, never an agent-writable Palace preference.
	if source != "admin" {
		return Config{}, invalidPolicy("Only the operator can change a standing agent permission default in Admin > Agents.")
	}
	id := string(edit.StandingAgentID)
	check := seam.PermissionTierFull
	if edit.Tier != nil {
		check = *edit.Tier
	}
	if err := validateStandingAgentTiers(map[string]seam.PermissionTier{id: check}); err != nil {
		return Config{}, err
	}
	if c.StandingAgentPermissionTiers == nil {
		c.StandingAgentPermissionTiers = make(map[string]seam.PermissionTier)
	}
	if edit.Tier == nil {
		delete(c.StandingAgentPermissionTiers, id)
	} else {
		c.StandingAgentPermissionTiers[id] = *edit.Tier
	}
	return c, nil
}

func applyStandingAgentTierFile(c *Config, from map[string]string, tiers *map[string]seam.PermissionTier) error {
	if tiers == nil {
		return nil
	}
	if err := validateStandingAgentTiers(*tiers); err != nil {
		return err
	}
	c.StandingAgentPermissionTiers = seam.ClonePermissionTierMap(*tiers)
	from["StandingAgentPermissionTiers"] = "file"
	return nil
}
