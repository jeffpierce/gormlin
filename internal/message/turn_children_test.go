package message

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func childTestAuthority(out io.Writer, ops ...*opState) *Authority {
	inFlight := make(map[seam.OpaqueID]*opState, len(ops))
	for _, op := range ops {
		inFlight[op.operationID] = op
	}
	return &Authority{log: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})), inFlight: inFlight}
}

func countingStopper(stops *atomic.Int32) OwnedChildStopper {
	return func(context.Context, CancellationCause) (ChildStopDisposition, error) {
		stops.Add(1)
		return ChildStopStopped, nil
	}
}

func observedAs(finished bool, err error) OwnedChildObserver {
	return func(context.Context) (bool, error) { return finished, err }
}

// Stopping a turn ends only that turn: every subagent it started is left
// running, the receipt and decision line say so, and the closing line counts
// what is still running from each subagent's saved state.
func TestCancelLeavesEveryChildTheTurnStartedRunning(t *testing.T) {
	var logs bytes.Buffer
	parent := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	separate := &opState{operationID: "separate-operation", traceID: "separate-trace", dispatchStarted: true}
	a := childTestAuthority(&logs, parent, separate)
	var stops atomic.Int32
	for origin, finished := range map[seam.OpaqueID]bool{"child-a": false, "child-b": false, "child-c": true} {
		if err := a.RegisterTurnChildStopper(parent.operationID, origin, countingStopper(&stops), observedAs(finished, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RegisterTurnChildStopper(separate.operationID, "separate-child", countingStopper(&stops), observedAs(false, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(context.Background(), parent.operationID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got := stops.Load(); got != 0 {
		t.Fatalf("a turn's stop stopped %d subagents; want none", got)
	}
	if s := parent.childStopSummary; s.Owned != 3 || s.LeftRunning != 3 || s.Stopped != 0 || s.CancelRequested != 0 {
		t.Fatalf("parent summary = %+v", s)
	}
	if got, want := a.childStopNotice(parent), "Turn stopped; 2 subagents it started are still running and 1 had already finished."; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if separate.cancelRequested || a.childStopNotice(separate) != "" {
		t.Fatal("another turn's stop state changed")
	}
	for _, want := range []string{
		`msg="message: children left running"`, "decision=left_running", `cause="a turn's stop ends only that turn"`,
		"parent_operation_id=parent-operation", "child_work_origin_ids=\"[child-a child-b child-c]\"",
		`msg="message: cancel"`, "children_owned=3 children_left_running=3 children_stopped=0 children_cancel_requested=0",
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log lacks %s:\n%s", want, logs.String())
		}
	}
	t.Log(logs.String())
}

// The per-child stop cancels that one subagent's own operation; the turn that
// started it and its other subagents are untouched.
func TestStoppingOneChildLeavesTheParentTurnAndOtherChildrenAlone(t *testing.T) {
	parent := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	childA := &opState{operationID: "child-a-operation", traceID: "child-a-trace", dispatchStarted: true}
	childB := &opState{operationID: "child-b-operation", traceID: "child-b-trace", dispatchStarted: true}
	a := childTestAuthority(io.Discard, parent, childA, childB)
	var stops atomic.Int32
	for _, origin := range []seam.OpaqueID{"child-a", "child-b"} {
		if err := a.RegisterTurnChildStopper(parent.operationID, origin, countingStopper(&stops), observedAs(false, nil)); err != nil {
			t.Fatal(err)
		}
	}
	outcome, err := a.Cancel(context.Background(), childA.operationID)
	if err != nil || outcome != seam.CancelEffectUnobserved {
		t.Fatalf("child cancel = %s, %v", outcome, err)
	}
	if !childA.cancelRequested || childB.cancelRequested || parent.cancelRequested || stops.Load() != 0 {
		t.Fatalf("child a=%v child b=%v parent=%v stops=%d", childA.cancelRequested, childB.cancelRequested, parent.cancelRequested, stops.Load())
	}
}

// A subagent admitted after Stop began (its spawn call was still admitting)
// is stopped at once with the parent-turn cause: no new work starts after
// Stop. Subagents admitted before the stop are still left running.
func TestChildAdmittedAfterStopIsStoppedBeforeRegistrationReturns(t *testing.T) {
	var logs bytes.Buffer
	op := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	a := childTestAuthority(&logs, op)
	var earlyStops atomic.Int32
	if err := a.RegisterTurnChildStopper(op.operationID, "early-child", countingStopper(&earlyStops), observedAs(false, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Cancel(context.Background(), op.operationID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	stops, observed := 0, false
	if err := a.RegisterTurnChildStopper(op.operationID, "late-child", func(_ context.Context, cause CancellationCause) (ChildStopDisposition, error) {
		stops++
		if cause != CancellationCauseParentTurnStop {
			t.Fatalf("late child cause = %q", cause)
		}
		return ChildStopStopped, nil
	}, func(context.Context) (bool, error) { observed = true; return false, nil }); err != nil {
		t.Fatal(err)
	}
	if stops != 1 || earlyStops.Load() != 0 {
		t.Fatalf("late stops=%d early stops=%d", stops, earlyStops.Load())
	}
	if s := op.childStopSummary; s.Owned != 2 || s.LeftRunning != 1 || s.Stopped != 1 {
		t.Fatalf("summary = %+v", s)
	}
	if got, want := a.childStopNotice(op), "Turn stopped; 1 subagent it started is still running and 1 it was still starting was stopped too."; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if observed {
		t.Fatal("a subagent stopped after admission was read as left running")
	}
	for _, want := range []string{"decision=stop_admitted_after_stop", `msg="message: child cancellation completed"`, "decision=stopped", "child_work_origin_id=late-child"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log lacks %s:\n%s", want, logs.String())
		}
	}
	t.Log(logs.String())
}

// Application exit is not a stop: it cancels every running operation without
// the subagent stop path, and the exiting turn gets no closing line.
func TestShutdownCancellationGivesNoStopLine(t *testing.T) {
	parent := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	child := &opState{operationID: "child-operation", traceID: "child-trace", dispatchStarted: true}
	a := childTestAuthority(io.Discard, parent, child)
	var stops atomic.Int32
	if err := a.RegisterTurnChildStopper(parent.operationID, "child-origin", countingStopper(&stops), observedAs(false, nil)); err != nil {
		t.Fatal(err)
	}
	a.requestShutdownCancellation()
	if !child.shutdownCancellation || !parent.shutdownCancellation || stops.Load() != 0 {
		t.Fatalf("parent=%v child=%v stops=%d", parent.shutdownCancellation, child.shutdownCancellation, stops.Load())
	}
	if notice := a.childStopNotice(parent); notice != "" {
		t.Fatalf("exit produced a stop line: %q", notice)
	}
}

func TestStopLineSaysWhatIsTrueNow(t *testing.T) {
	for _, tc := range []struct {
		counts childNoticeCounts
		want   string
	}{
		{childNoticeCounts{running: 3}, "Turn stopped; 3 subagents it started are still running."},
		{childNoticeCounts{running: 1}, "Turn stopped; 1 subagent it started is still running."},
		{childNoticeCounts{finished: 2}, "Turn stopped; 2 subagents it started had already finished."},
		{childNoticeCounts{running: 1, unread: 1}, "Turn stopped; 1 subagent it started is still running and 1 could not be checked."},
		{childNoticeCounts{unread: 2}, "Turn stopped; 2 subagents it started could not be checked."},
		{childNoticeCounts{lateStopped: 1}, "Turn stopped; 1 subagent it was still starting was stopped too."},
		{childNoticeCounts{running: 2, finished: 1, lateStopped: 2}, "Turn stopped; 2 subagents it started are still running, 1 had already finished and 2 it was still starting were stopped too."},
		{childNoticeCounts{lateUnconfirmed: 1}, "Turn stopped; the stop of 1 subagent it was still starting could not be confirmed."},
		{childNoticeCounts{}, ""},
	} {
		if got := tc.counts.sentence(); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.counts, got, tc.want)
		}
	}
}

func TestUnreadableChildIsCountedAsNotChecked(t *testing.T) {
	op := &opState{operationID: "parent-operation", traceID: "parent-trace", dispatchStarted: true}
	a := childTestAuthority(io.Discard, op)
	var stops atomic.Int32
	_ = a.RegisterTurnChildStopper(op.operationID, "running-child", countingStopper(&stops), observedAs(false, nil))
	_ = a.RegisterTurnChildStopper(op.operationID, "unreadable-child", countingStopper(&stops), observedAs(false, errors.New("read failed")))
	if _, err := a.Cancel(context.Background(), op.operationID); err != nil {
		t.Fatal(err)
	}
	if got, want := a.childStopNotice(op), "Turn stopped; 1 subagent it started is still running and 1 could not be checked."; got != want || stops.Load() != 0 {
		t.Fatalf("notice = %q (want %q), stops=%d", got, want, stops.Load())
	}
}
