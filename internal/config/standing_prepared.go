package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedStandingAgent is an agent read from its Palace entries before any
// publication, so no Palace read happens under the write lock.
type PreparedStandingAgent struct {
	authority *Authority
	value     *seam.StandingAgentDefinition
}

func (a *Authority) PrepareStandingAgent(ctx context.Context, revision uint64, id seam.OpaqueID) (*PreparedStandingAgent, error) {
	if a == nil {
		return nil, agentUnavailable("authority_unavailable")
	}
	definition, err := a.ResolveStandingAgent(ctx, seam.ConfigRevisionInt(int64(revision)), id)
	if err != nil {
		return nil, err
	}
	return &PreparedStandingAgent{authority: a, value: seam.CloneStandingAgentDefinition(definition)}, nil
}

// VerifyPreparedStandingAgent hands back the prepared agent. There is no
// pinned revision, digest or election left to re-check (project lead, 2026-10-27).
func (a *Authority) VerifyPreparedStandingAgent(_ context.Context, p *PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	if a == nil || p == nil || p.authority != a {
		return nil, agentUnavailable("prepared_definition_owner_invalid")
	}
	return seam.CloneStandingAgentDefinition(p.value), nil
}
