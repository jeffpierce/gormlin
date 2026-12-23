package dagcontrol

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (f *cancelFlight) kept() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.delivered)
}

// gormlin_bugs:633: the 4,097th response threw away every one the sweep had not recorded.
func TestStopResponsesInFlightAreNotLost(t *testing.T) {
	var flight cancelFlight
	const stops = 5000
	id := func(i int) seam.OpaqueID { return seam.OpaqueID(fmt.Sprintf("attempt-%d", i)) }
	for i := range stops {
		flight.begin(id(i))
		flight.end(id(i), fmt.Sprintf("response-%d", i))
	}
	for i := range stops {
		if got := flight.response(id(i)); got != fmt.Sprintf("response-%d", i) {
			t.Fatalf("stop %d of %d lost its response: %q", i, stops, got)
		}
	}
}

func (f *cancelRouteFixture) untilNoResponseKept(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); f.service.flight.kept() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d responses are still kept", f.service.flight.kept())
		}
	}
}

func TestStopResponseLeavesOnceTheRunHoldsIt(t *testing.T) {
	f := newCancelRouteFixture(t)
	operation := seam.NewOpaqueID()
	f.control(t, seam.WorkerRosterStopReply{Disposition: "cancel_requested",
		Invocation: &seam.WorkInvocation{WorkOriginID: f.workOrigin, Sequence: 3, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}},
		WorkStop:   &seam.WorkOperatorStopReceipt{WorkOriginID: f.workOrigin, LatestOperationID: operation, InvocationSequence: 3}}, seam.CancelledBeforeStart)
	f.untilNoResponseKept(t)
	if got := f.savedResponse(t); got != string(seam.CancelledBeforeStart) {
		t.Fatalf("the run holds response %q", got)
	}

	// A sweep that listed the cancel before it was recorded does not ask the child again.
	f.service.flight.begin(f.attemptID)
	f.service.recordStop(dag.CancelWork{RunID: f.runID, TaskID: f.taskID, AttemptID: f.attemptID, WorkOriginID: f.workOrigin})
	if f.realStops != 1 || !f.service.flight.begin(f.attemptID) {
		t.Fatalf("a recorded cancel was delivered again (%d stops), or its slot was kept", f.realStops)
	}
	f.service.flight.end(f.attemptID, "")

	// A repeated Cancel asks the child again and saves nothing, so no sweep comes for its response.
	out, err := f.service.ControlDAG(context.Background(), seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(),
		Action: seam.DAGActionCancel, RunID: f.runID, TaskID: f.taskID})
	if err != nil || out.Disposition != "already_cancelling" || f.realStops != 2 {
		t.Fatalf("repeated cancel = %+v, %v, %d stops", out, err, f.realStops)
	}
	f.untilNoResponseKept(t)
}
