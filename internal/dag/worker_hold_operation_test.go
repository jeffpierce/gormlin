package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The open hold of a waiting operation is found by that operation, and a
// reply ruling built from it is applied, after which the operation has no
// open hold.
func TestOpenHoldOfOperationIsAnswerable(t *testing.T) {
	s, _ := holdReentryFixture(t)
	s.workerWaiting = func(seam.OpaqueID, string) bool { return true }
	ctx := context.Background()
	if _, found, err := s.OpenHoldOfOperation(ctx, "another-operation"); err != nil || found {
		t.Fatalf("unrelated operation: found=%v err=%v", found, err)
	}
	hold, found, err := s.OpenHoldOfOperation(ctx, "operation")
	if err != nil || !found || hold.HoldID != "hold" || hold.RunID != "run" || hold.TaskID != "task" || hold.AttemptID != "attempt" {
		t.Fatalf("open hold: found=%v err=%v hold=%+v", found, err, hold)
	}
	out, err := s.RuleHold(ctx, seam.DAGHoldRulingCommand{CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: hold.RunID,
		TaskID: hold.TaskID, ExpectedAttemptID: hold.AttemptID, HoldID: hold.HoldID, ExpectedHoldGeneration: hold.Generation,
		Action: "reply", Reply: "go ahead; resolve the conflict in stateTopic.ts"})
	if err != nil || !out.Applied {
		t.Fatalf("reply ruling: applied=%v err=%v mutation=%+v", out.Applied, err, out)
	}
	if _, found, err = s.OpenHoldOfOperation(ctx, "operation"); err != nil || found {
		t.Fatalf("answered hold still open: found=%v err=%v", found, err)
	}
}
