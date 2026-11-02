package plan

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validObjective(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	return validText("objective", text, MaxObjectiveChars)
}

// ValidSteps checks a declared step list against the goal bounds and fills a
// missing status with pending. At least one step is required unless allowEmpty.
func ValidSteps(steps []seam.GoalStep, allowEmpty bool) ([]seam.GoalStep, error) {
	if len(steps) == 0 && !allowEmpty {
		return nil, fmt.Errorf("a plan declares at least one step")
	}
	if len(steps) > seam.MaxGoalSteps {
		return nil, fmt.Errorf("a plan holds at most %d steps; this one has %d", seam.MaxGoalSteps, len(steps))
	}
	out := make([]seam.GoalStep, len(steps))
	for i, step := range steps {
		step.Text = strings.TrimSpace(step.Text)
		if step.Text == "" {
			return nil, fmt.Errorf("step %d has no text", i+1)
		}
		if n := utf8.RuneCountInString(step.Text); n > seam.MaxGoalStepChars {
			return nil, fmt.Errorf("step %d is %d characters; the limit is %d", i+1, n, seam.MaxGoalStepChars)
		}
		switch step.Status {
		case "":
			step.Status = seam.GoalStepPending
		case seam.GoalStepPending, seam.GoalStepInProgress, seam.GoalStepDone:
		default:
			return nil, fmt.Errorf("step %d has status %q; use pending, in_progress or done", i+1, step.Status)
		}
		out[i] = step
	}
	return out, nil
}
