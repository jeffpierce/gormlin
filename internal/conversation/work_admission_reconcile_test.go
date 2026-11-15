package conversation

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExactRetainedAdmissionReconcilesStopAndHandoff(t *testing.T) {
	s, producer, dispatch, command, accepted := workStopFixture(t)
	barrier := &appendBarrier{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{}), failure: errors.New("synthetic append failure")}
	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, err := dispatch.BeginWorkDispatchWithRetainedStop(barrier, command, accepted, func(_ context.Context, cause seam.WorkStopCause) (seam.CancelOutcome, error) {
			if cause != seam.WorkStopParent {
				t.Errorf("changed stop cause: %q", cause)
			}
			if calls.Add(1) == 1 {
				return "", errors.New("synthetic callback failure")
			}
			return seam.CancelledBeforeStart, nil
		})
		done <- err
	}()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not reach transcript")
	}
	_, stopErr := s.StopChildWorkForOrigin(context.Background(), producer, "stop", dispatch.command.WorkOriginID, seam.WorkStopParent)
	var unsettled *seam.WorkAdmissionUnsettledError
	if !errors.As(stopErr, &unsettled) || unsettled.OperationID != accepted.OperationID {
		close(barrier.release)
		t.Fatalf("wrong pending Stop: %v", stopErr)
	}
	close(barrier.release)
	if err := <-done; !errors.As(err, &unsettled) {
		t.Fatalf("failure did not preserve uncertainty: %v", err)
	}
	changed := command
	changed.Stream = !changed.Stream
	if err := dispatch.ReconcileWorkDispatch(context.Background(), changed, accepted); err == nil {
		t.Fatal("changed original request reconciled")
	}
	if err := dispatch.ReconcileWorkDispatch(context.Background(), command, accepted); err != nil {
		t.Fatalf("exact retry failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("stop callback attempts = %d", calls.Load())
	}
	if err := dispatch.CompleteRetainedWorkDispatch(accepted.OperationID); err != nil {
		t.Fatalf("handoff failed: %v", err)
	}
	if err := dispatch.CompleteRetainedWorkDispatch(accepted.OperationID); err != nil {
		t.Fatalf("same handoff was not idempotent: %v", err)
	}
	_, replay, err := dispatch.Prepare(context.Background())
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID {
		t.Fatalf("original acceptance not replayed: %+v %v", replay, err)
	}
}
