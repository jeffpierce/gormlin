package goals

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendEfficiencyAcceptance keeps an operator's efficiency acceptance event
// in the goal it is about. The efficiency service owns its meaning; the goal
// file only keeps it with the goal.
func (s *Store) AppendEfficiencyAcceptance(ctx context.Context, event seam.GoalEfficiencyAcceptanceEvent) error {
	if event.GoalID == "" || event.AcceptanceID == "" || event.PrincipalID == "" {
		return fmt.Errorf("goals: efficiency acceptance needs its goal, id and principal")
	}
	return s.mutate(event.GoalID, func(g *goal) error {
		if g.body.PrincipalID != event.PrincipalID {
			return fmt.Errorf("goals: goal %s is outside the acceptance principal's scope", event.GoalID)
		}
		g.body.Acceptances = append(g.body.Acceptances, event)
		return nil
	})
}

// EfficiencyAcceptances returns the principal's acceptance events, oldest
// first, for one goal or for every goal of one standing agent.
func (s *Store) EfficiencyAcceptances(ctx context.Context, principal, goalID, standing seam.OpaqueID) ([]seam.GoalEfficiencyAcceptanceEvent, error) {
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	out := []seam.GoalEfficiencyAcceptanceEvent{}
	for _, g := range goals {
		if g.body.PrincipalID != principal || (goalID != "" && g.id() != goalID) || (standing != "" && g.body.StandingAgentID != standing) {
			continue
		}
		out = append(out, g.body.Acceptances...)
	}
	return out, nil
}
