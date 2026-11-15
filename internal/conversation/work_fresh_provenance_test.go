package conversation

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFreshWorkCandidateIsInvalidatedByIndependentRestore(t *testing.T) {
	origin, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	work.mu.Lock()
	work.origins[origin] = workOriginEntry{origin: dispatchOrigin{kind: "child", operationID: operation}}
	work.mu.Unlock()
	t.Cleanup(func() { forgetFreshWorkOrigin(origin); work.mu.Lock(); delete(work.origins, origin); work.mu.Unlock() })
	owner := armFreshWorkOrigin(context.Background(), origin, operation)
	qualifyFreshWorkOriginRestore(owner, origin)
	markFreshWorkOrigin(owner, origin)
	work.mu.Lock()
	marked := work.freshOrigins[origin] == operation
	work.mu.Unlock()
	if !marked {
		t.Fatal("the successful owner's own restore invalidated its candidate")
	}
	owner = armFreshWorkOrigin(context.Background(), origin, operation)
	restored := make(chan struct{})
	go func() { qualifyFreshWorkOriginRestore(context.Background(), origin); close(restored) }()
	<-restored
	markFreshWorkOrigin(owner, origin)
	work.mu.Lock()
	_, marked = work.freshOrigins[origin]
	work.mu.Unlock()
	if marked {
		t.Fatal("independent restore allowed a later fresh mark")
	}
}

type freshScanBarrier struct {
	context.Context
	once             sync.Once
	entered, release chan struct{}
}

func (c *freshScanBarrier) Err() error {
	pcs := make([]uintptr, 4)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	frame, _ := frames.Next()
	if strings.HasSuffix(frame.Function, "(*WorkDispatch).retainedWorkReplay") {
		c.once.Do(func() { close(c.entered); <-c.release })
	}
	return c.Context.Err()
}

func TestFreshWorkRestoreDuringHistoryScanCannotAuthorizeDispatch(t *testing.T) {
	_, _, dispatch, _, _ := workStopFixture(t)
	barrier := &freshScanBarrier{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, _, err := dispatch.Prepare(barrier); done <- err }()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("history scan did not reach final qualification")
	}
	qualifyFreshWorkOriginRestore(context.Background(), dispatch.command.WorkOriginID)
	close(barrier.release)
	var typed seam.TypedError
	if err := <-done; !errors.As(err, &typed) || typed.UnderlyingCause.Type != "work_replay_absence_unknown" {
		t.Fatalf("restored origin was authorized as fresh: %v", err)
	}
}
