package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A work admission that fails is over at once: the send returns the ordinary
// cause, the operation leaves the in-flight table, and the next send for the same
// conversation is admitted. Nothing is retained for a later reconcile and no
// capacity is counted.
func TestWorkAdmissionFailureIsReleasedAtOnce(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	failure := errors.New("synthetic admission write failure")
	state.beginFailure = failure
	_, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.Is(err, failure) || errors.As(err, &pending) {
		t.Fatalf("failed admission did not return its ordinary cause: %v", err)
	}
	a.mu.Lock()
	inFlight := len(a.inFlight)
	a.mu.Unlock()
	if inFlight != 0 {
		t.Fatalf("failed admission left %d operations in flight", inFlight)
	}
	state.mu.Lock()
	state.beginFailure, state.beginSuccess, state.stage = nil, true, 0
	state.mu.Unlock()
	if _, err = a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink); err != nil {
		t.Fatalf("the next send was blocked by the failed admission: %v", err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the next send was not dispatched")
	}
}

// A panic inside the admission callback releases the operation and continues
// unchanged.
func TestWorkAdmissionPanicIsReleasedAndRethrownUnchanged(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	sentinel := &struct{ marker string }{marker: "original"}
	state.panicValue = sentinel
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	}()
	if recovered != sentinel {
		t.Fatalf("original panic not preserved: %v", recovered)
	}
	a.mu.Lock()
	inFlight := len(a.inFlight)
	a.mu.Unlock()
	if inFlight != 0 {
		t.Fatalf("panicked admission left %d operations in flight", inFlight)
	}
	state.mu.Lock()
	state.panicValue, state.beginSuccess, state.stage = nil, true, 0
	state.mu.Unlock()
	if _, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink); err != nil {
		t.Fatalf("the next send was blocked by the panicked admission: %v", err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the next send was not dispatched")
	}
}
func TestRetainedWorkAdmissionReplayDoesNotSkipHandoff(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	state.beginSuccess, state.completeFailures = true, 1 // the handoff acknowledgement is what is pending
	_, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) {
		t.Fatalf("pending admission: %v", err)
	}
	if outcome, _ := a.Cancel(ctx, pending.OperationID); outcome != seam.CancelledBeforeStart {
		t.Fatalf("stop: %s", outcome)
	}
	state.mu.Lock()
	state.stage = 2 // replay is visible while the original local job is held
	state.mu.Unlock()
	result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != pending.OperationID {
		t.Fatalf("replay skipped handoff: %+v %v", result, err)
	}
	accepted, _, _, _ := sink.snapshot()
	if len(accepted) != 1 || adapter.callCount() != 0 {
		t.Fatalf("handoff accepted=%d provider=%d", len(accepted), adapter.callCount())
	}
}

func TestRetainedWorkInitialAdmissionAwaitsAck(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	state.beginSuccess, state.completeFailures = true, 1
	_, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) || pending.OperationID == "" {
		t.Fatalf("missing original pending owner: %v", err)
	}
	if adapter.callCount() != 0 {
		t.Fatal("provider started before handoff acknowledgment")
	}
	if result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink); err != nil || result.Accepted.OperationID != pending.OperationID {
		t.Fatalf("ack retry changed operation: %+v %v", result, err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("acknowledged work was not dispatched")
	}
	if adapter.callCount() != 1 {
		t.Fatalf("provider calls = %d", adapter.callCount())
	}
}

func TestRetainedWorkAckPanicRetriesWithoutDuplicate(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	sentinel := &struct{ marker string }{marker: "ack panic"}
	state.beginSuccess, state.completePanic = true, sentinel
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	}()
	if recovered != sentinel {
		t.Fatalf("ack panic replaced: %v", recovered)
	}
	if adapter.callCount() != 0 {
		t.Fatal("provider started before acknowledgment returned")
	}
	state.mu.Lock()
	operation := state.operation
	state.mu.Unlock()
	result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != operation {
		t.Fatalf("ack panic retry: %+v %v", result, err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("retried operation was not dispatched")
	}
	if adapter.callCount() != 1 {
		t.Fatalf("provider calls = %d", adapter.callCount())
	}
}
