package goals

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateSteps checks a whole step list against the bounds.
func validateSteps(steps []seam.GoalStep) error {
	if len(steps) > seam.MaxGoalSteps {
		return refuse(seam.CodeJobInvalid, "goals: a goal holds at most %d steps; this one has %d", seam.MaxGoalSteps, len(steps))
	}
	for i, step := range steps {
		if strings.TrimSpace(step.Text) == "" {
			return refuse(seam.CodeJobInvalid, "goals: step %d has no text", i+1)
		}
		if n := utf8.RuneCountInString(step.Text); n > seam.MaxGoalStepChars {
			return refuse(seam.CodeJobInvalid, "goals: step %d is %d characters; the limit is %d", i+1, n, seam.MaxGoalStepChars)
		}
		if !validStepStatus(step.Status) {
			return refuse(seam.CodeJobInvalid, "goals: step %d has status %q; use pending, in_progress or done (each step is an object with text and status, not a plain string)", i+1, step.Status)
		}
	}
	return nil
}

func defaultMissingStepStatuses(steps []seam.GoalStep) int {
	defaulted := 0
	for i := range steps {
		if steps[i].Status == "" {
			steps[i].Status = seam.GoalStepPending
			defaulted++
		}
	}
	return defaulted
}

func validStepStatus(status seam.GoalStepStatus) bool {
	switch status {
	case seam.GoalStepPending, seam.GoalStepInProgress, seam.GoalStepDone:
		return true
	}
	return false
}

// applyStepProgress applies a progress command's step statuses (by position) or
// whole-list replacement to the goal's current steps.
func (s *Store) applyStepProgress(g *goal, p *seam.GoalProgress, caller seam.GoalCommandContext) error {
	if p == nil {
		return nil
	}
	if p.Steps != nil {
		if caller.Actor != seam.GoalActorOperator && p.Source != "codex_native" {
			return refuse(seam.CodeJobInvalid, "goals: an agent changes the step list through revise, not progress")
		}
		if err := validateSteps(p.Steps); err != nil {
			return err
		}
		g.body.Spec.Steps = append([]seam.GoalStep(nil), p.Steps...)
		s.log.Info("goal steps replaced by progress", "module", "goals", "goal_id", g.id(), "steps", len(p.Steps), "source", p.Source, "actor", caller.Actor)
	}
	for _, u := range p.StepUpdates {
		if u.Step < 1 || u.Step > len(g.body.Spec.Steps) {
			return refuse(seam.CodeJobInvalid, "goals: step %d does not exist; this goal has %d steps (positions start at 1)", u.Step, len(g.body.Spec.Steps))
		}
		if !validStepStatus(u.Status) {
			return refuse(seam.CodeJobInvalid, "goals: step %d status %q is not pending, in_progress or done", u.Step, u.Status)
		}
	}
	for _, u := range p.StepUpdates {
		g.body.Spec.Steps[u.Step-1].Status = u.Status
	}
	if len(p.StepUpdates) > 0 {
		done := 0
		for _, st := range g.body.Spec.Steps {
			if st.Status == seam.GoalStepDone {
				done++
			}
		}
		s.log.Info("goal steps progressed", "module", "goals", "goal_id", g.id(), "updates", len(p.StepUpdates), "done", done, "steps", len(g.body.Spec.Steps), "actor", caller.Actor)
	}
	return nil
}

// reviseOnlyChangesSteps reports whether a new spec equals the current one
// apart from the step list. An agent without a direct human request may revise
// only the steps.
func reviseOnlyChangesSteps(current, next seam.GoalSpec) bool {
	a, b := current, next
	normalizeSpecContent(&a)
	normalizeSpecContent(&b)
	a.Steps, b.Steps = nil, nil
	b.Target = a.Target
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	return string(ra) == string(rb)
}
