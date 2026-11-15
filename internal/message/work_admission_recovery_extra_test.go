package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedWorkAdmissionPanicKeepsExactOwner(t *testing.T) {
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
	state.mu.Lock()
	operation := state.operation
	state.mu.Unlock()
	if outcome, err := a.CancelWithCause(ctx, operation, CancellationCause(seam.WorkStopParent)); err != nil || outcome != seam.CancelledBeforeStart {
		t.Fatalf("panic lost cancellable operation: %s %v", outcome, err)
	}
	result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != operation {
		t.Fatalf("panic retry changed operation: %+v %v", result, err)
	}
	if adapter.callCount() != 0 {
		t.Fatal("cancelled panic-recovered operation reached provider")
	}
}

func TestRetainedWorkAdmissionReplayDoesNotSkipHandoff(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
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

func TestWorkAdmissionCapacityBeforeRouting(t *testing.T) {
	a, state, adapter, sink := retainedWorkAuthority(t)
	var occupied []*opState
	for i := 0; i < maxPendingWorkAdmissions; i++ {
		op := &opState{}
		if !a.reserveWorkAdmissionSlot(op) {
			t.Fatalf("slot %d refused", i)
		}
		occupied = append(occupied, op)
	}
	defer func() {
		for _, op := range occupied {
			a.releaseWorkAdmissionSlot(op)
		}
	}()
	if _, err := a.SendWork(context.Background(), &retainedWorkPermit{state: state, command: state.command}, sink); err == nil {
		t.Fatal("capacity limit was not enforced")
	}
	state.mu.Lock()
	marks, finishes := state.marks, append([]bool(nil), state.finished...)
	state.mu.Unlock()
	if marks != 0 || len(finishes) != 1 || finishes[0] || adapter.callCount() != 0 {
		t.Fatalf("capacity rejection crossed effect boundary: marks=%d finishes=%v provider=%d", marks, finishes, adapter.callCount())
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
