package goals

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseSecondGoal enforces one goal that is not completed or stopped per
// conversation for an agent's create: the agent revises or completes the
// existing goal instead. The caller holds s.mu.
func (s *Store) refuseSecondGoal(spec seam.GoalSpec) error {
	all, err := s.all()
	if err != nil {
		return err
	}
	for _, g := range all {
		if g.body.State == seam.GoalCompleted || g.body.State == seam.GoalStopped {
			continue
		}
		if g.body.StandingAgentID == spec.Target.StandingAgentID && g.body.Original.ConversationID == spec.Target.Original.ConversationID {
			s.log.Info("goal create refused: conversation already has a goal", "module", "goals", "existing_goal_id", g.id(),
				"state", g.body.State, "conversation_id", spec.Target.Original.ConversationID)
			return seam.TypedError{Code: seam.CodeGoalActiveExists, Message: fmt.Sprintf(
				"this conversation already has goal %s (%s, revision %d, objective %q); revise or complete that goal instead of creating another",
				g.id(), g.body.State, g.revision(), g.body.Spec.Objective)}
		}
	}
	return nil
}
