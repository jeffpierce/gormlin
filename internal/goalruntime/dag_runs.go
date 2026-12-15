package goalruntime

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) outstandingDAGRuns(ctx context.Context, goal seam.GoalView, principal seam.OpaqueID) ([]seam.GoalDAGRunObservation, error) {
	if r.dagRunReader == nil {
		return nil, nil
	}
	runs, err := r.dagRunReader.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: goal.GoalID,
		PrincipalID: principal, StandingAgentID: goal.Target.StandingAgentID, TargetConversationIDs: goalTargetConversationIDs(goal.Target)})
	if err != nil {
		return nil, fmt.Errorf("read accepted Goal Jobs runs: %w", err)
	}
	return runs, nil
}

// goalTargetConversationIDs lists every chat on the goal's target chain, oldest first, once each.
func goalTargetConversationIDs(target seam.GoalTarget) []seam.OpaqueID {
	ids := []seam.OpaqueID{target.Original.ConversationID}
	for _, link := range target.SuccessorLinks {
		ids = append(ids, link.Predecessor.ConversationID, link.Successor.ConversationID)
	}
	ids = append(ids, target.Current.ConversationID)
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; id != "" && !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}
