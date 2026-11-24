package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type coldStopAdapter struct {
	entered   chan struct{}
	cancelled chan struct{}
}

func (*coldStopAdapter) BindingID() seam.OpaqueID { return "binding" }

func (a *coldStopAdapter) Dispatch(ctx context.Context, _ seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
	close(a.entered)
	<-ctx.Done()
	close(a.cancelled)
	return seam.DispatchOutcome{}, ctx.Err()
}

func TestLiveChildStopSignalsMessageAuthorityWhileChildLoadIsHeld(t *testing.T) {
	ctx := context.Background()
	s, producer, dispatch, _, _ := workStopFixture(t)
	adapter := &coldStopAdapter{entered: make(chan struct{}), cancelled: make(chan struct{})}
	authority := messageStopWitnessAuthority(t, s, adapter)
	sink := &stopWitnessSink{results: make(chan seam.Result, 1)}
	sent, err := authority.SendWork(ctx, dispatch, sink)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-adapter.entered:
	case result := <-sink.results:
		t.Fatalf("dispatch ended before it entered the adapter: %+v", result)
	case <-time.After(5 * time.Second):
		t.Fatal("child did not enter the adapter")
	}

	origin := dispatch.command.WorkOriginID
	placement, err := s.homes.Jobs.BeginPlacement(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	defer placement.Release()

	st, err := s.childStateEntry()
	if err != nil {
		t.Fatal(err)
	}
	// Hold the cold full-load gate with an already admitted target in memory.
	// The former Stop path takes this gate even when all live facts are known.
	st.loadMu.Lock()
	st.mu.Lock()
	st.loaded = false
	st.mu.Unlock()
	loadDone := make(chan error, 1)
	go func() { loadDone <- s.LoadChildOrigins() }()
	defer func() {
		st.loadMu.Unlock()
		if err := <-loadDone; err != nil {
			t.Errorf("full child load: %v", err)
		}
	}()

	started := time.Now()
	stopped := make(chan error, 1)
	go func() {
		reply, err := s.StopChildWorkForOrigin(ctx, producer, "cold-stop", origin)
		if err != nil {
			stopped <- err
			return
		}
		if reply.Disposition != "cancel_requested" || reply.Invocation == nil || reply.WorkStop == nil ||
			reply.Invocation.Accepted.OperationID != sent.Accepted.OperationID ||
			reply.WorkStop.LatestOperationID != sent.Accepted.OperationID {
			stopped <- errors.New("Stop did not qualify the target operation and fence its origin")
			return
		}
		outcome, err := authority.Cancel(ctx, reply.Invocation.Accepted.OperationID)
		if err == nil && outcome != seam.CancelEffectUnobserved {
			err = errors.New("message authority did not signal the running operation")
		}
		stopped <- err
	}()
	select {
	case err = <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live Stop waited for the held full child load or assignment placement")
	}
	select {
	case <-adapter.cancelled:
		t.Logf("exact operation %s observed cancellation with full child load and placement held after %s", sent.Accepted.OperationID, time.Since(started))
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not observe the cancellation signal")
	}
	select {
	case result := <-sink.results:
		if result.Outcome != seam.OutcomeCancelled || result.OperationID != sent.Accepted.OperationID {
			t.Fatalf("unexpected terminal result: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("target cancellation did not produce a terminal result")
	}
}
