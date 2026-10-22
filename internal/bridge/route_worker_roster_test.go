package bridge

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rosterStopFake struct{ reply seam.WorkerRosterStopReply }

func (f rosterStopFake) StopChildForOperator(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	return f.reply, nil
}

func TestWorkerRosterStopCancelsExactAcceptedOperationDuringPreparation(t *testing.T) {
	const operation = seam.OpaqueID("latest-child-continuation")
	const staleOperation = seam.OpaqueID("completed-original-operation")
	const origin = seam.OpaqueID("child-origin")
	called := make(chan seam.OpaqueID, 1)
	channel := &fakePageChannel{}
	lanes := NewLanes(LaneConfig{}, nil)
	defer lanes.Close(context.Background())
	router := &Router{ch: channel, log: slog.Default()}
	deps := Deps{
		Endpoint: &seam.SurfaceEndpoint{PrincipalID: "operator"}, Lanes: lanes,
		WorkerRosterStop: rosterStopFake{reply: seam.WorkerRosterStopReply{Disposition: "cancel_requested", WorkStop: &seam.WorkOperatorStopReceipt{StopID: "stop"}, Invocation: &seam.WorkInvocation{Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}}}},
		Authority: &fakeAuthority{cancelFunc: func(_ context.Context, id seam.OpaqueID) (seam.CancelOutcome, error) {
			called <- id
			return seam.CancelledBeforeStart, nil
		}},
	}
	router.handle(string(KindCommand), rawEnvelope(t, seam.WorkerRosterSchema, "corr", map[string]any{"action": "stop", "work_origin_id": origin, "operation_id": staleOperation}), deps)
	select {
	case got := <-called:
		if got != operation {
			t.Fatalf("cancelled %q, want exact accepted operation %q", got, operation)
		}
	case <-time.After(time.Second):
		t.Fatal("roster Stop did not reach MessageAuthority.Cancel")
	}
}
