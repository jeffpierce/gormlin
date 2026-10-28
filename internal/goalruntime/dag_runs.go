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
	ids, err := goalTargetConversationIDs(goal.Target)
	if err != nil {
		return nil, err
	}
	runs, err := r.dagRunReader.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: goal.GoalID,
		PrincipalID: principal, StandingAgentID: goal.Target.StandingAgentID, TargetConversationIDs: ids})
	if err != nil {
		return nil, fmt.Errorf("read accepted Goal Jobs runs: %w", err)
	}
	for _, run := range runs {
		if run.GoalID != goal.GoalID || run.GoalOwnerStandingAgentID != goal.Target.StandingAgentID {
			return nil, fmt.Errorf("accepted Goal Jobs run differs from exact Goal owner")
		}
	}
	return runs, nil
}

func goalTargetConversationIDs(target seam.GoalTarget) ([]seam.OpaqueID, error) {
	if target.ChainState == "unavailable" || target.StandingAgentID == "" || target.Original.StandingAgentID != target.StandingAgentID || target.Current.StandingAgentID != target.StandingAgentID {
		return nil, fmt.Errorf("Goal target chain has inconsistent standing-agent identity")
	}
	cursor := target.Original
	ids := []seam.OpaqueID{cursor.ConversationID}
	for _, link := range target.SuccessorLinks {
		if link.Predecessor.ConversationID != cursor.ConversationID || link.Predecessor.StandingAgentID != target.StandingAgentID ||
			link.Successor.ConversationID == "" || link.Successor.StandingAgentID != target.StandingAgentID {
			return nil, fmt.Errorf("Goal target successor differs from its owner")
		}
		cursor = link.Successor
		ids = append(ids, cursor.ConversationID)
	}
	if cursor.ConversationID != target.Current.ConversationID || cursor.StandingAgentID != target.Current.StandingAgentID {
		return nil, fmt.Errorf("Goal current target differs from its recorded successor chain")
	}
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			return nil, fmt.Errorf("Goal target chain contains an empty conversation")
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out, nil
}
