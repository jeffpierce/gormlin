package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type preparedDAGAgent struct {
	value *config.PreparedStandingAgent
	err   error
}

// A read-only replay probe keeps an exact committed command independent of
// current Palace availability. The writer still checks replay to close races.
func (s *Store) replayCreate(ctx context.Context, cmd seam.DAGCreateCommand, digest string) (seam.DAGMutation, bool, error) {
	var out seam.DAGMutation
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, false, err
	}
	defer tx.Close()
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM surface_endpoints WHERE endpoint_id=?", string(cmd.Endpoint.EndpointID)).Scan(&principal); err != nil {
		return out, false, err
	}
	var priorDigest, priorJSON string
	err = tx.QueryRow(ctx, "SELECT request_digest,mutation_json FROM dag_commands WHERE command_id=? AND principal_id=?", string(cmd.CommandID), principal).Scan(&priorDigest, &priorJSON)
	if sqlNoRows(err) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if priorDigest != digest {
		return out, true, conflict("command_changed", "The DAG command identity already names a different request")
	}
	out, err = scanMutation(priorJSON)
	if err == nil {
		out.Replayed = true
	}
	return out, true, err
}

// Resolve exact referenced definitions before acquiring the DAG writer.
// Keep errors beside each seat so the writer preserves task-order validation.
func (s *Store) prepareCreateAgents(ctx context.Context, cmd seam.DAGCreateCommand) map[seam.OpaqueID]preparedDAGAgent {
	agents := make(map[seam.OpaqueID]preparedDAGAgent, len(cmd.Definition.Tasks))
	for _, task := range cmd.Definition.Tasks {
		if _, seen := agents[task.StandingAgentID]; seen {
			continue
		}
		value, err := s.configuration.PrepareStandingAgent(ctx, cmd.ExpectedConfigRevision, task.StandingAgentID)
		agents[task.StandingAgentID] = preparedDAGAgent{value: value, err: err}
	}
	return agents
}
