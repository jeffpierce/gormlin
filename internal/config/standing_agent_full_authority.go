package config

import (
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) HasStandingAgentFullAuthority(id seam.OpaqueID) bool {
	if id == seam.StandingAgentID {
		return true
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return id != "" && a.config.StandingAgentFullAuthority[id]
}

func applyStandingAgentFullAuthority(c *Config, source string, edit seam.StandingAgentFullAuthorityEdit) error {
	if source != "admin" {
		return invalidPolicy("Only the operator can change Same authority as Prime in Admin > Standing agents.")
	}
	id := edit.StandingAgentID
	if id == seam.StandingAgentID {
		return invalidPolicy("Prime always has full authority.")
	}
	if id == "" || strings.ContainsAny(string(id), "*?") || strings.IndexFunc(string(id), unicode.IsSpace) >= 0 {
		return invalidPolicy("A full authority edit requires an exact standing agent id.")
	}
	if !edit.Granted {
		delete(c.StandingAgentFullAuthority, id)
		return nil
	}
	if c.StandingAgentFullAuthority == nil {
		c.StandingAgentFullAuthority = make(map[seam.OpaqueID]bool)
	}
	c.StandingAgentFullAuthority[id] = true
	return nil
}

func (a *Authority) logStandingAgentAuthorityChanges(before, after map[seam.OpaqueID]bool, revision uint64, source string) {
	for id, granted := range after {
		if id != seam.StandingAgentID && granted && !before[id] {
			a.log.Info("standing agent full authority changed", "module", "config", "receipt", true,
				"standing_agent_id", id, "granted", true, "config_revision", revision, "source", source)
		}
	}
	for id, granted := range before {
		if id != seam.StandingAgentID && granted && !after[id] {
			a.log.Info("standing agent full authority changed", "module", "config", "receipt", true,
				"standing_agent_id", id, "granted", false, "config_revision", revision, "source", source)
		}
	}
}
