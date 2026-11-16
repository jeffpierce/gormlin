package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGuardedCancelReleasesBeforeCallbacks(t *testing.T) {
	var scope sync.Mutex
	op := &opState{operationID: "target", dispatchStarted: true}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{op.operationID: op}}
	guard := func(_ context.Context, target seam.OpaqueID) (func(), error) {
		if target != op.operationID {
			t.Fatalf("guard target = %s", target)
		}
		scope.Lock()
		return scope.Unlock, nil
	}
	callbacks, children := 0, 0
	op.cancelFunc = func() {
		if !scope.TryLock() {
			t.Fatal("scope held during cancellation")
		}
		scope.Unlock()
		if _, err := a.Cancel(context.Background(), "missing"); err != nil {
			t.Fatal(err)
		}
		callbacks++
	}
	// A guarded stop of the turn leaves the subagent it started running.
	if err := a.RegisterTurnChildStopper(op.operationID, "child", func(context.Context, CancellationCause) (ChildStopDisposition, error) {
		if !scope.TryLock() {
			t.Fatal("scope held during child callback")
		}
		scope.Unlock()
		children++
		return ChildStopStopped, nil
	}, func(context.Context) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		outcome, err := a.CancelWithGuard(context.Background(), op.operationID, CancellationCauseParentTurnStop, guard)
		if err != nil || outcome != seam.CancelEffectUnobserved {
			t.Fatalf("cancel = %s, %v", outcome, err)
		}
	}
	if callbacks != 2 || children != 0 || op.childStopSummary.LeftRunning != 1 || op.cancellationCause != CancellationCauseParentTurnStop {
		t.Fatalf("callbacks=%d children=%d left=%d cause=%s", callbacks, children, op.childStopSummary.LeftRunning, op.cancellationCause)
	}
}

func TestGuardedCancelRefusalAndPanicCleanup(t *testing.T) {
	var scope sync.Mutex
	op := &opState{operationID: "target"}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{op.operationID: op}}
	refused := errors.New("scope changed")
	guard := func(context.Context, seam.OpaqueID) (func(), error) { scope.Lock(); return scope.Unlock, refused }
	if _, err := a.CancelWithGuard(context.Background(), op.operationID, "", guard); !errors.Is(err, refused) {
		t.Fatalf("guard refusal = %v", err)
	}
	if op.cancelRequested || !scope.TryLock() {
		t.Fatal("refusal changed target or leaked scope")
	}
	scope.Unlock()
	if _, err := a.CancelWithGuard(context.Background(), op.operationID, "", nil); err == nil {
		t.Fatal("nil guard accepted")
	}
	missing, err := a.CancelWithGuard(context.Background(), "missing", "", func(context.Context, seam.OpaqueID) (func(), error) {
		scope.Lock()
		return scope.Unlock, nil
	})
	if err != nil || missing != seam.CancelNotFound || op.cancelRequested {
		t.Fatalf("missing target = %s, %v; changed existing target=%v", missing, err, op.cancelRequested)
	}
	a.inFlight["wrong-key"] = op
	if _, err := a.CancelWithGuard(context.Background(), "wrong-key", "", func(context.Context, seam.OpaqueID) (func(), error) {
		scope.Lock()
		return scope.Unlock, nil
	}); err == nil || op.cancelRequested {
		t.Fatalf("inconsistent target err=%v changed=%v", err, op.cancelRequested)
	}
	op.cancelFunc = func() { panic("synthetic callback panic") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected callback panic")
			}
		}()
		_, _ = a.CancelWithGuard(context.Background(), op.operationID, "", func(context.Context, seam.OpaqueID) (func(), error) {
			scope.Lock()
			return scope.Unlock, nil
		})
	}()
	if !scope.TryLock() {
		t.Fatal("callback panic leaked scope")
	}
	scope.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !op.cancelRequested {
		t.Fatal("callback panic lost committed cancellation")
	}
}
