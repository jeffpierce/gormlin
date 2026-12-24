package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A question asked just before a steer ended the turn must not keep the next
// turn waiting; one another turn asked stays open.
func TestAHoldAskedWhileTheSteerLandedIsWithdrawn(t *testing.T) {
	cut := seam.ChildResultObservation{Source: seam.ChildResultSource{OperationID: "op"}, TaskTurn: &seam.TaskTurn{Open: true, InterruptedBy: "agent:prime:main"}}
	asked := &holdDoc{ID: "asked", AttemptID: "a", Operation: "op", State: holdOpen}
	other := &holdDoc{ID: "other", AttemptID: "a", Operation: "op-2", State: holdOpen}
	r := &runDoc{Holds: []*holdDoc{asked, other}}
	if !settleHolds(r, []observed{{attempt: "a", open: &cut}}) || asked.State != holdWithdrawn || other.State != holdOpen {
		t.Fatalf("asked %s, other %s", asked.State, other.State)
	}
}
