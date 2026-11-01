package goals

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendEfficiencyAcceptance keeps an operator's efficiency acceptance event
// in the goal it is about. The efficiency service owns its meaning; the goal
// file only keeps it with the goal.
func (s *Store) AppendEfficiencyAcceptance(ctx context.Context, event seam.GoalEfficiencyAcceptanceEvent) error {
	if event.GoalID == "" || event.AcceptanceID == "" {
		return fmt.Errorf("goals: efficiency acceptance needs its goal and id")
	}
	return s.mutate(event.GoalID, func(g *goal) error {
		g.body.Acceptances = append(g.body.Acceptances, event)
		return nil
	})
}

// AppendEfficiencyAssessment keeps a computed assessment in the goal it is about.
func (s *Store) AppendEfficiencyAssessment(ctx context.Context, assessment seam.GoalEfficiencyAssessment) error {
	if assessment.GoalID == "" || assessment.AssessmentID == "" {
		return fmt.Errorf("goals: efficiency assessment needs its goal and id")
	}
	return s.mutate(assessment.GoalID, func(g *goal) error {
		g.body.Assessments = append(g.body.Assessments, assessment)
		return nil
	})
}

// EfficiencyAssessments returns the stored assessments of the goals in scope,
// oldest first.
func (s *Store) EfficiencyAssessments(ctx context.Context, goalID, standing seam.OpaqueID) ([]seam.GoalEfficiencyAssessment, error) {
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	out := []seam.GoalEfficiencyAssessment{}
	for _, g := range goals {
		if (goalID != "" && g.id() != goalID) || (standing != "" && g.body.StandingAgentID != standing) {
			continue
		}
		out = append(out, g.body.Assessments...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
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
		if (goalID != "" && g.id() != goalID) || (standing != "" && g.body.StandingAgentID != standing) {
			continue
		}
		out = append(out, g.body.Acceptances...)
	}
	return out, nil
}
