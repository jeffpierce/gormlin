package message

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCancelStopsOnlyChildrenOwnedByTheExactParentTurn(t *testing.T) {
	parent := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	separate := &opState{operationID: "separate-operation", traceID: "separate-trace", dispatchStarted: true}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{
		parent.operationID: parent, separate.operationID: separate,
	}}
	parentStops, separateStops := 0, 0
	if err := a.RegisterTurnChildStopper(parent.operationID, "parent-child", func(_ context.Context, cause CancellationCause) (ChildStopDisposition, error) {
		parentStops++
		if cause != CancellationCauseParentTurnStop {
			t.Fatalf("child cause = %q", cause)
		}
		return ChildStopStopped, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterTurnChildStopper(separate.operationID, "separate-child", func(context.Context, CancellationCause) (ChildStopDisposition, error) {
		separateStops++
		return ChildStopStopped, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(context.Background(), parent.operationID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if parentStops != 1 || separateStops != 0 {
		t.Fatalf("stopped parent=%d separate=%d; want exact owner only", parentStops, separateStops)
	}
	notice := a.childStopNotice(parent)
	if !strings.Contains(notice, "Stopped 1 subagent it dispatched.") {
		t.Fatalf("parent stop notice = %q", notice)
	}
}

func TestChildAdmittedAfterStopIsStoppedBeforeRegistrationReturns(t *testing.T) {
	op := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{op.operationID: op}}
	if _, err := a.Cancel(context.Background(), op.operationID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	stops := 0
	if err := a.RegisterTurnChildStopper(op.operationID, "late-child", func(_ context.Context, cause CancellationCause) (ChildStopDisposition, error) {
		stops++
		if cause != CancellationCauseParentTurnStop {
			t.Fatalf("late child cause = %q", cause)
		}
		return ChildStopStopped, nil
	}); err != nil {
		t.Fatal(err)
	}
	if stops != 1 || !strings.Contains(a.childStopNotice(op), "Stopped 1 subagent it dispatched.") {
		t.Fatalf("late child stop count=%d summary=%+v", stops, op.childStopSummary)
	}
}
