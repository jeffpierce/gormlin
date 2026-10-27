package config

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readStandingAgents lists every agent from its Palace entries. One agent
// whose entries can't be read is a refusal; the others still list.
func (a *Authority) readStandingAgents(ctx context.Context, _ Snapshot) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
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
