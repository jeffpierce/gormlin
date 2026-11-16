package dag

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTaskGatesNameTheHeldTaskAWaitingTaskSitsBehind(t *testing.T) {
	task := func(id, state string) *taskDoc { return &taskDoc{ID: seam.OpaqueID(id), State: state} }
	run := &runDoc{
		Tasks: []*taskDoc{task("build", "running"), task("integrate", "held"), task("review", "pending"), task("ship", "pending"), task("test", "pending")},
		Edges: []edgeDoc{{Parent: "integrate", Child: "review"}, {Parent: "review", Child: "ship"}, {Parent: "build", Child: "test"}},
	}
	gates := taskGates(run)
	if gates["review"] != "integrate" || gates["ship"] != "integrate" {
		t.Fatalf("waiting tasks behind the held task must be gated by it: %v", gates)
	}
	if _, ok := gates["test"]; ok {
		t.Fatalf("a task waiting on running work is pending, not gated: %v", gates)
	}
	run.StopRequested = true
	if gates = taskGates(run); len(gates) != 0 {
		t.Fatalf("a stopping run gates nothing: %v", gates)
	}
}
