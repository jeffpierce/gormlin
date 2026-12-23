package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A process that ended right after it saved an open turn, before the turn was
// recorded as waking no one, left the task between two turns all the same.
func TestStartKeepsAnOpenJobsTask(t *testing.T) {
	open := seam.ChildResultObservation{ResultID: "result", ResultSequence: 1, Outcome: seam.OutcomeCompleted, TaskTurn: &seam.TaskTurn{Open: true, Turn: 1}}
	rec := childOriginRecord{Results: []seam.ChildResultObservation{open}}
	if evidence, cause := startSettledBy(jobfiles.Job{State: jobStateForOutcome(seam.OutcomeCompleted)}, rec); evidence != RestartTaskOpen {
		t.Fatalf("between two turns: evidence %q, cause %q", evidence, cause)
	}
	if evidence, cause := startSettledBy(jobfiles.Job{State: jobfiles.StateRunning}, rec); cause != RestartLeftUnfinished {
		t.Fatalf("inside the next turn: evidence %q, cause %q", evidence, cause)
	}
}
