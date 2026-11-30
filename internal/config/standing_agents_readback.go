package config

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ListStandingAgents lists every agent from its Palace entries. One agent
// whose entries can't be read is a refusal; the others still list. This is the
// only enumeration of agents: Admin, Teams, route init and removal guards all
// call it.
func (a *Authority) ListStandingAgents(ctx context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	entries := a.standingAgentEntries()
	if entries == nil {
		return []seam.StandingAgentDefinition{}, []seam.StandingAgentRefusal{}, nil
	}
	agents, refusals, err := entries.ListStandingAgents(ctx)
	if err != nil {
		return nil, nil, err
	}
	if agents == nil {
		agents = []seam.StandingAgentDefinition{}
	}
	if refusals == nil {
		refusals = []seam.StandingAgentRefusal{}
	}
	return agents, refusals, nil
}

func standingReadRefusal(id seam.OpaqueID, revision uint64, err error) seam.StandingAgentRefusal {
	refusal := seam.StandingAgentRefusal{StandingAgentID: id, Revision: revision, Code: seam.CodeRouteUnavailable, Cause: "definition_read_failed"}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		refusal.Code = typed.Code
		refusal.Cause = typed.Message
	}
	return refusal
}

// refusalCauseType is the typed cause classification behind a refusal, so the
// log line can say why instead of repeating the fixed sentence a person reads.
func refusalCauseType(err error) string {
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		return ""
	}
	return typed.UnderlyingCause.Type
}
