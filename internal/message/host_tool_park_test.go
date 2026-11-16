package message

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func activityState(t *testing.T, a *Authority) seam.ActiveWorkState {
	t.Helper()
	snapshot, err := a.readActiveWork(context.Background(), "agent", "conversation", false)
	if err != nil || len(snapshot.Operations) != 1 {
		t.Fatalf("activity = %+v, %v", snapshot, err)
	}
	return snapshot.Operations[0].State
}

func parkingOp() (*opState, *Authority) {
	op := testWaitingOp("op")
	op.journalAdmitted, op.standingAgentID, op.conversationID = true, "agent", "conversation"
	return op, testOperatorAuthority(map[seam.OpaqueID]*opState{"op": op})
}

// A running host call that asks the person mid-call reads as waiting on the
// person for exactly as long as it asks, without waiting for itself to drain.
func TestRunningToolParksAsWaitingOnThePersonAndResumes(t *testing.T) {
	op, a := parkingOp()
	leave, err := a.enterTool(op)(context.Background(), "mcp-call", false)
	if err != nil || activityState(t, a) != seam.ActiveWorkRunning {
		t.Fatalf("running call admission = %v, state %s", err, activityState(t, a))
	}
	parked := make(chan func(context.Context) error, 1)
	go func() {
		resume, parkErr := a.parkRunningTool(op)(context.Background(), "mcp-call")
		if parkErr != nil {
			t.Errorf("park: %v", parkErr)
		}
		parked <- resume
	}()
	var resume func(context.Context) error
	select {
	case resume = <-parked:
	case <-time.After(2 * time.Second):
		t.Fatal("a running call waited on its own host call and never parked")
	}
	if !a.IsOperatorWaiting("op", "mcp-call") || activityState(t, a) != seam.ActiveWorkOperatorWait || a.parkedWaitCount() != 1 {
		t.Fatalf("parked call reads waiting=%v state=%s parked=%d", a.IsOperatorWaiting("op", "mcp-call"), activityState(t, a), a.parkedWaitCount())
	}
	if err := resume(context.Background()); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if a.IsOperatorWaiting("op", "mcp-call") || activityState(t, a) != seam.ActiveWorkRunning || a.parkedWaitCount() != 0 || op.hostCalls != 1 {
		t.Fatalf("resumed call reads waiting=%v state=%s parked=%d host_calls=%d", a.IsOperatorWaiting("op", "mcp-call"), activityState(t, a), a.parkedWaitCount(), op.hostCalls)
	}
	if err := leave(context.Background()); err != nil || op.hostCalls != 0 {
		t.Fatalf("call completion = %v, host calls %d", err, op.hostCalls)
	}
}

// Stopping the turn while the call is parked clears the wait, and the call's
// host count still balances.
func TestParkedRunningToolClearsWhenTheTurnStops(t *testing.T) {
	op, a := parkingOp()
	leave, _ := a.enterTool(op)(context.Background(), "mcp-call", false)
	ctx, stop := context.WithCancel(context.Background())
	op.cancelFunc = stop
	resume, err := a.parkRunningTool(op)(ctx, "mcp-call")
	if err != nil || activityState(t, a) != seam.ActiveWorkOperatorWait {
		t.Fatalf("park = %v, state %s", err, activityState(t, a))
	}
	if _, err := a.Cancel(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if err := resume(ctx); err == nil {
		t.Fatal("a stopped turn resumed its parked call")
	}
	if a.IsOperatorWaiting("op", "mcp-call") || a.parkedWaitCount() != 0 || op.hostCalls != 1 {
		t.Fatalf("stopped park left waiting=%v parked=%d host_calls=%d", a.IsOperatorWaiting("op", "mcp-call"), a.parkedWaitCount(), op.hostCalls)
	}
	_ = leave(context.Background())
}

// An agent question queued behind the parked call is promoted when the call
// resumes and still waits for the call, which keeps running, to finish.
func TestQueuedWaitStillWaitsForTheResumedCall(t *testing.T) {
	op, a := parkingOp()
	leave, _ := a.enterTool(op)(context.Background(), "mcp-call", false)
	resume, err := a.parkRunningTool(op)(context.Background(), "mcp-call")
	if err != nil {
		t.Fatal(err)
	}
	queued := make(chan func(context.Context) error, 1)
	go func() {
		complete, _ := a.enterTool(op)(context.Background(), "ask-user", true)
		queued <- complete
	}()
	waitForOperatorQueue(t, a, op, []string{"ask-user"})
	if err := resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-queued:
		t.Fatal("the queued question parked while the resumed call was still running")
	case <-time.After(30 * time.Millisecond):
	}
	_ = leave(context.Background())
	select {
	case complete := <-queued:
		if !a.IsOperatorWaiting("op", "ask-user") {
			t.Fatal("the queued question did not become the wait")
		}
		_ = complete(context.Background())
	case <-time.After(time.Second):
		t.Fatal("the queued question never parked after the call finished")
	}
}
