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

// Resolve exact referenced definitions before writing the run.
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
