package config

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetStandingAgentEntries installs the Palace agents reader once the Palace is
// open. Agents are Palace entries (project lead, 2026-10-27: "It takes a soul entry, a
// role entry, and agent_instructions entry, no hashes, no nothing").
func (a *Authority) SetStandingAgentEntries(entries seam.StandingAgentEntries) {
	if a == nil {
		return
	}
	a.standingAgentsMu.Lock()
	a.standingAgents = entries
	a.standingAgentsMu.Unlock()
}

func (a *Authority) standingAgentEntries() seam.StandingAgentEntries {
	a.standingAgentsMu.RLock()
	defer a.standingAgentsMu.RUnlock()
	return a.standingAgents
}

// ResolveStandingAgent reads the agent's agent_def and the soul, role and
// agent_instructions entries it names, as they are right now, and gives it, from
// the live settings, the name the person asked to be called and the database the
// setup profile routes the about role to, so an edit applies to the next turn. The revision argument is not consulted: nothing about an
// agent is pinned to a config revision. A nil definition means the default
// agent has no agent_def yet.
func (a *Authority) ResolveStandingAgent(ctx context.Context, _ seam.ConfigRevision, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	definition, err := a.resolveStandingAgentEntries(ctx, id)
	if definition == nil || err != nil {
		return definition, err
	}
	out := seam.CloneStandingAgentDefinition(definition)
	out.PersonName, out.AboutDatabase = a.liveIdentity()
	return out, nil
}

// ConversationEffortDefaults reads the live definition and Admin setting used
// by chat's effort projection without refreshing unrelated settings consumers.
func (a *Authority) ConversationEffortDefaults(ctx context.Context, id seam.OpaqueID) (agentEffort, agentThinkingLevel, adminThinkingLevel string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	definition, err := a.resolveStandingAgentEntries(ctx, id)
	if err != nil {
		return "", "", "", err
	}
	a.mu.RLock()
	adminThinkingLevel = a.config.ThinkingLevel
	a.mu.RUnlock()

	if definition != nil {
		if definition.Effort != nil {
			agentEffort = *definition.Effort
		}
		if definition.ThinkingLevel != nil {
			agentThinkingLevel = *definition.ThinkingLevel
		}
	}
	return agentEffort, agentThinkingLevel, adminThinkingLevel, nil
}

func (a *Authority) resolveStandingAgentEntries(ctx context.Context, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	if a == nil {
		return nil, agentUnavailable("authority_unavailable")
	}
	if id == "" {
		return nil, agentUnavailable("identity_missing")
	}
	entries := a.standingAgentEntries()
	if entries == nil {
		if id == seam.StandingAgentID {
			return nil, nil
		}
		return nil, agentUnavailable("palace_agents_unavailable")
	}
	definition, err := entries.ReadStandingAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	if definition == nil && id != seam.StandingAgentID {
		return nil, agentUnavailable("identity_unavailable")
	}
	return definition, nil
}

// ResolveStandingAgentWithoutAuthority serves stores composed without the configuration
// authority (older tests): only the default agent exists there, undefined.
func ResolveStandingAgentWithoutAuthority(_ context.Context, _ uint64, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	if id == seam.StandingAgentID {
		return nil, nil
	}
	return nil, agentUnavailable("palace_agents_unavailable")
}

func (a *Authority) ResolveStandingAgentBinding(ctx context.Context, revision seam.ConfigRevision, bindingID seam.OpaqueID) (seam.BindingCoordinate, error) {
	number, err := configRevisionNumber(revision)
	if err != nil {
		return seam.BindingCoordinate{}, agentUnavailable("config_revision_invalid")
	}
	if a == nil {
		return seam.BindingCoordinate{}, agentUnavailable("binding_unavailable")
	}
	var bindings []seam.BindingCoordinate
	// The binding is looked up in the live settings; a save after the turn
	// was accepted is logged by readCurrent. A removed binding still refuses below.
	snapshot := a.Current()
	if a.homes != nil {
		snapshot, err = a.readCurrent(number, "standing_agent_binding")
		if err != nil {
			return seam.BindingCoordinate{}, err
		}
	}
	for _, binding := range snapshot.Config.Bindings {
		bindings = append(bindings, binding.Coordinate)
	}
	var found *seam.BindingCoordinate
	for _, binding := range bindings {
		if binding.ModelBindingID != bindingID {
			continue
		}
		if found != nil {
			return seam.BindingCoordinate{}, agentUnavailable("binding_ambiguous")
		}
		value := binding
		found = &value
	}
	if found == nil {
		return seam.BindingCoordinate{}, agentUnavailable("binding_unavailable")
	}
	return *found, nil
}

func configRevisionNumber(revision seam.ConfigRevision) (uint64, error) {
	if revision.IsZero() {
		return 0, fmt.Errorf("missing config revision")
	}
	raw, err := json.Marshal(revision)
	if err != nil || len(raw) == 0 || raw[0] == '"' || string(raw) == "null" {
		return 0, fmt.Errorf("config revision must be canonical numeric")
	}
	return strconv.ParseUint(string(raw), 10, 64)
}

func agentUnavailable(cause string) error {
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: "The standing-agent definition is unavailable.", UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: cause}}
}

var _ seam.StandingAgentResolver = (*Authority)(nil)
