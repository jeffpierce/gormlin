package goals

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalViewCore(row goalRow) (seam.GoalView, error) {
	var spec seam.GoalSpec
	var original seam.ConversationCoordinate
	if err := json.Unmarshal([]byte(row.spec), &spec); err != nil {
		return seam.GoalView{}, fmt.Errorf("goals: saved specification is invalid: %w", err)
	}
	normalizeSpecContent(&spec)
	if err := json.Unmarshal([]byte(row.original), &original); err != nil {
		return seam.GoalView{}, fmt.Errorf("goals: saved original target is invalid: %w", err)
	}
	target := seam.GoalTarget{PrincipalID: seam.OpaqueID(row.principal), StandingAgentID: seam.OpaqueID(row.standing),
		Original: original, Current: original, SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}
	view := seam.GoalView{GoalID: seam.OpaqueID(row.id), Revision: row.revision, State: seam.GoalState(row.state), Spec: spec, Target: target,
		Progress: []seam.GoalProgress{}, BudgetObservations: []seam.GoalBudgetObservation{}}
	if row.blocker != "" {
		var blocker seam.GoalBlocker
		if err := json.Unmarshal([]byte(row.blocker), &blocker); err != nil {
			return seam.GoalView{}, fmt.Errorf("goals: saved blocker is invalid: %w", err)
		}
		view.Blocker = &blocker
	}
	view.CreatedAt, _ = time.Parse(time.RFC3339Nano, row.created)
	view.UpdatedAt, _ = time.Parse(time.RFC3339Nano, row.updated)
	return view, nil
}
