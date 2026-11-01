package message

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func testOperatorAuthority(ops map[seam.OpaqueID]*opState) *Authority {
	return &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), stopCh: make(chan struct{}), inFlight: ops}
}

func testWaitingOp(id seam.OpaqueID) *opState {
	return &opState{operationID: id, dispatchStarted: true, executionActive: true,
		hostGate: make(chan struct{}), hostCallsChanged: make(chan struct{})}
}

func TestDuplicateOperatorWaitsQueueInOrderAndCancelIndividually(t *testing.T) {
	op := testWaitingOp("op")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{"op": op})
	first, err := a.enterTool(op)(context.Background(), "call-1", true)
	if err != nil || !a.IsOperatorWaiting("op", "call-1") {
		t.Fatalf("first wait did not park: wait=%v err=%v", a.IsOperatorWaiting("op", "call-1"), err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	queued2 := make(chan error, 1)
	go func() {
		_, waitErr := a.enterTool(op)(ctx2, "call-2", true)
		queued2 <- waitErr
	}()
	waitForOperatorQueue(t, a, op, []string{"call-2"})
	queued3 := make(chan func(context.Context) error, 1)
	queued3Err := make(chan error, 1)
	go func() {
		complete, waitErr := a.enterTool(op)(context.Background(), "call-3", true)
		queued3 <- complete
		queued3Err <- waitErr
	}()
	waitForOperatorQueue(t, a, op, []string{"call-2", "call-3"})

	cancel2()
	select {
	case err := <-queued2:
		if err == nil {
			t.Fatal("cancelled queued wait was admitted")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not release queued wait")
	}
	waitForOperatorQueue(t, a, op, []string{"call-3"})
	if err := first(context.Background()); err != nil {
		t.Fatalf("first wait completion: %v", err)
	}
	var third func(context.Context) error
	select {
	case third = <-queued3:
	case <-time.After(time.Second):
		t.Fatal("next queued wait did not become active")
	}
	if err := <-queued3Err; err != nil || !a.IsOperatorWaiting("op", "call-3") {
		t.Fatalf("third wait was not promoted: live=%v err=%v", a.IsOperatorWaiting("op", "call-3"), err)
	}
	if err := third(context.Background()); err != nil {
		t.Fatalf("third wait completion: %v", err)
	}
	if a.parkedWaitCount() != 0 || op.operatorWaitActive || len(op.operatorWaitQueue) != 0 {
		t.Fatalf("operator waits did not clean up: parked=%d active=%v queued=%d", a.parkedWaitCount(), op.operatorWaitActive, len(op.operatorWaitQueue))
	}
}

func TestOperatorWaitsHaveNoGlobalCountLimitAndCancelByOperation(t *testing.T) {
	const count = 132
	ops := make(map[seam.OpaqueID]*opState, count)
	for i := 0; i < count; i++ {
		id := seam.OpaqueID(fmt.Sprintf("op-%03d", i))
		ops[id] = testWaitingOp(id)
	}
	a := testOperatorAuthority(ops)
	completions := make([]func(context.Context) error, count)
	cancel129, cancelOperation129 := context.WithCancel(context.Background())
	defer cancelOperation129()
	for i := 0; i < count; i++ {
		id := seam.OpaqueID(fmt.Sprintf("op-%03d", i))
		waitCtx := context.Background()
		if i == 129 {
			waitCtx = cancel129
			ops[id].cancelFunc = cancelOperation129
		}
		complete, err := a.enterTool(ops[id])(waitCtx, "call", true)
		if err != nil {
			t.Fatalf("operator wait %d refused: %v", i, err)
		}
		completions[i] = complete
	}
	if got := a.parkedWaitCount(); got != count {
		t.Fatalf("parked wait observation=%d, want %d", got, count)
	}
	outcome, err := a.Cancel(context.Background(), "op-129")
	if err != nil || outcome != seam.CancelEffectUnobserved {
		t.Fatalf("Cancel(op-129)=%s, %v, want effect_unobserved", outcome, err)
	}
	if err := completions[129](cancel129); err == nil {
		t.Fatal("cancelled operation resumed its operator wait")
	}
	if a.IsOperatorWaiting("op-129", "call") || !a.IsOperatorWaiting("op-128", "call") || !a.IsOperatorWaiting("op-130", "call") {
		t.Fatal("cancelling one operation changed a sibling operator wait")
	}
	for i, complete := range completions {
		if i == 129 {
			continue
		}
		if err := complete(context.Background()); err != nil {
			t.Fatalf("complete operator wait %d: %v", i, err)
		}
	}
	if got := a.parkedWaitCount(); got != 0 {
		t.Fatalf("parked wait counter after cleanup=%d, want 0", got)
	}
}

func TestOperatorWaitBlocksNormalAdmissionUntilWaitEnds(t *testing.T) {
	op := testWaitingOp("op")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{"op": op})
	complete, err := a.enterTool(op)(context.Background(), "hold", true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	normalDone := make(chan error, 1)
	go func() {
		_, waitErr := a.enterTool(op)(ctx, "normal", false)
		normalDone <- waitErr
	}()
	select {
	case err := <-normalDone:
		t.Fatalf("normal tool bypassed active hold: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if err := complete(context.Background()); err != nil {
		t.Fatalf("complete hold: %v", err)
	}
	select {
	case err := <-normalDone:
		if err != nil {
			t.Fatalf("normal tool did not resume after hold: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("normal tool gate did not wake when hold ended")
	}
}

func waitForOperatorQueue(t *testing.T, a *Authority, op *opState, want []string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		got := make([]string, len(op.operatorWaitQueue))
		for i, item := range op.operatorWaitQueue {
			got[i] = item.callID
		}
		a.mu.Unlock()
		if len(got) == len(want) {
			match := true
			for i := range got {
				match = match && got[i] == want[i]
			}
			if match {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("operator wait queue did not become %v", want)
}
