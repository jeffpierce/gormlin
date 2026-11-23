package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkerRosterStopUnconfirmedAdmission(t *testing.T) {
	for _, tc := range []struct{ operation, visible string }{
		{"operation-123", "operation-123"},
		{"sk-proj-abcdefghijklmnop", ""},
		{strings.Repeat("x", 129), ""},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			channel := &fakePageChannel{}
			lanes := NewLanes(nil)
			defer lanes.Close(context.Background())
			router := &Router{ch: channel, log: slog.Default()}
			pending := &seam.WorkAdmissionUnsettledError{OperationID: seam.OpaqueID(tc.operation), Cause: fmt.Errorf("TOKEN=private-storage-cause")}
			deps := Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "operator"}, Lanes: lanes, Authority: &fakeAuthority{}, WorkerRosterStop: rosterStopErrorFake{err: fmt.Errorf("wrapped: %w", pending)}}
			router.handle(string(KindCommand), rawEnvelope(t, seam.WorkerRosterSchema, "corr", map[string]any{"action": "stop", "work_origin_id": "origin"}), deps)
			waitForPosts(t, channel, 1)
			posted, ok := channel.snapshot()[0].payload.(errorPayload)
			if !ok {
				t.Fatal("missing structured error reply")
			}
			message := posted.Error.Message
			if !strings.Contains(message, "still starting") || strings.Contains(message, "private-storage-cause") {
				t.Fatalf("unconfirmed admission was lost or leaked: %q", message)
			}
			if strings.Contains(message, tc.operation) {
				t.Fatalf("operation id belongs in the log, not the reply: %q", message)
			}
		})
	}
}

type rosterStopFake struct{ reply seam.WorkerRosterStopReply }

func (f rosterStopFake) StopChildForOperator(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	return f.reply, nil
}

type rosterStopErrorFake struct{ err error }

func (f rosterStopErrorFake) StopChildForOperator(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	return seam.WorkerRosterStopReply{}, f.err
}

func TestWorkerRosterStopShowsBoundedRedactedCause(t *testing.T) {
	channel := &fakePageChannel{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	router := &Router{ch: channel, log: slog.Default()}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "operator"}, Lanes: lanes, Authority: &fakeAuthority{},
		WorkerRosterStop: rosterStopErrorFake{err: seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Saved producer unavailable; TOKEN=secret-value"}}}
	router.handle(string(KindCommand), rawEnvelope(t, seam.WorkerRosterSchema, "corr", map[string]any{"action": "stop", "work_origin_id": "origin"}), deps)
	waitForPosts(t, channel, 1)
	posted, ok := channel.snapshot()[0].payload.(errorPayload)
	if !ok {
		t.Fatal("missing structured error reply")
	}
	if !strings.Contains(posted.Error.Message, "Saved producer unavailable") || strings.Contains(posted.Error.Message, "secret-value") || !strings.Contains(posted.Error.Message, "[REDACTED]") {
		t.Fatalf("stop cause was lost or leaked: %q", posted.Error.Message)
	}
}

func TestWorkerRosterStopCancelsExactAcceptedOperationDuringPreparation(t *testing.T) {
	const operation = seam.OpaqueID("latest-child-continuation")
	const staleOperation = seam.OpaqueID("completed-original-operation")
	const origin = seam.OpaqueID("child-origin")
	called := make(chan seam.OpaqueID, 2)
	channel := &fakePageChannel{}
	lanes := NewLanes(nil)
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
	// Act first: the operation the page named is cancelled at once (a completed one is a harmless no-op),
	// then the retained stop names the latest accepted operation, which is cancelled too.
	got := map[seam.OpaqueID]bool{}
	for len(got) < 2 {
		select {
		case id := <-called:
			got[id] = true
		case <-time.After(time.Second):
			t.Fatalf("roster Stop cancelled %v, want both %q and the exact accepted operation %q", got, staleOperation, operation)
		}
	}
	if !got[operation] || !got[staleOperation] {
		t.Fatalf("cancelled %v, want %q and %q", got, staleOperation, operation)
	}
}
