package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This store is a local in-memory stub. It has no network or provider calls.
type stopTruthStore struct {
	seam.LiveControlStore
	known     bool
	authErr   error
	recorded  chan seam.LiveControlCommand
	authCalls int
}

func (s *stopTruthStore) AuthorizeControl(context.Context, seam.LiveControlActor, seam.OpaqueID) (bool, error) {
	s.authCalls++
	return s.known, s.authErr
}
func (s *stopTruthStore) Record(_ context.Context, command seam.LiveControlCommand) error {
	s.recorded <- command
	return nil
}
func (s *stopTruthStore) Finish(context.Context, seam.LiveControlActor, seam.OpaqueID, seam.LiveControlResult) error {
	return nil
}

// The fake never opens a socket or provider process. It simulates a native
// participant that changed before the provider's own Stop could be issued.
type staleStopProvider struct{ err error }

func (staleStopProvider) Snapshot() seam.ProviderLiveState { return seam.ProviderLiveState{} }
func (p staleStopProvider) Apply(context.Context, seam.ProviderLiveCommand, func(context.Context) error) (seam.ProviderLiveResult, error) {
	return seam.ProviderLiveResult{Reason: "control_target_stale_or_unavailable"}, p.err
}

func stopFixture(t *testing.T, live bool, provider seam.ProviderLiveControl) (*Authority, *stopTruthStore, *opState, context.Context) {
	t.Helper()
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	op := &opState{operationID: "op", cancelFunc: cancel, dispatchStarted: true}
	store := &stopTruthStore{known: true, recorded: make(chan seam.LiveControlCommand, 4)}
	a.inFlight["op"] = op
	a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{}}
	if live {
		v := &liveInvocation{authority: a, op: op, handle: provider, finished: make(chan struct{}),
			target: seam.LiveControlTarget{OperationID: "op", UsageAttemptID: "attempt", ControlGeneration: 9}}
		a.live.invocations["op"] = v
	}
	return a, store, op, ctx
}

func stopRequest(id string) seam.LiveControlBegin {
	return seam.LiveControlBegin{CommandID: seam.OpaqueID(id), Action: seam.LiveControlStop, Target: seam.LiveControlTarget{OperationID: "op"},
		Actor: seam.LiveControlActor{PrincipalID: "p", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "p"}}}
}

// Stop needs only the operation id: it cancels the operation, a second Stop is
// a success that does nothing, and both are recorded after the fact.
func TestStopByOperationIDActsThenRepeatsAsNoOp(t *testing.T) {
	a, store, op, turn := stopFixture(t, true, nil)
	first, err := a.ControlLive(context.Background(), stopRequest("stop-1"))
	if err != nil || first.Result == nil || first.Result.Disposition != seam.LiveDispositionActed || !first.Result.LocalCancellationRequested || turn.Err() == nil || !op.cancelRequested {
		t.Fatalf("Stop by id did not cancel the operation: %+v, %v", first.Result, err)
	}
	second, err := a.ControlLive(context.Background(), stopRequest("stop-2"))
	if err != nil || second.Result == nil || second.Result.Disposition != seam.LiveDispositionAlreadyStopping || second.State != seam.LiveControlAlreadyDone || second.Result.LocalCancellationRequested {
		t.Fatalf("a repeated Stop was not a no-op success: %+v, %v", second.Result, err)
	}
	got := map[seam.OpaqueID]string{}
	for i := 0; i < 2; i++ {
		c := <-store.recorded
		got[c.CommandID] = c.Result.Disposition
	}
	if got["stop-1"] != seam.LiveDispositionActed || got["stop-2"] != seam.LiveDispositionAlreadyStopping {
		t.Fatalf("both Stops must be recorded after acting: %v", got)
	}
	close(a.live.invocations["op"].finished)
	a.live.controlWG.Wait()
}

// An operation that is in flight but has no live registration (still queued)
// is stopped too: Stop never needs a registered owner.
func TestStopCancelsInFlightOperationWithoutLiveOwner(t *testing.T) {
	a, _, op, turn := stopFixture(t, false, nil)
	got, err := a.ControlLive(context.Background(), stopRequest("stop-1"))
	if err != nil || got.Result == nil || got.Result.Disposition != seam.LiveDispositionActed || turn.Err() == nil || !op.cancelRequested {
		t.Fatalf("an unregistered in-flight operation was not stopped: %+v, %v", got.Result, err)
	}
	a.live.controlWG.Wait()
}

// An operation that is over, or never was, is a success that says which.
func TestStopOfEndedOrUnknownOperationReportsDisposition(t *testing.T) {
	for _, known := range []bool{true, false} {
		a, store, _, _ := stopFixture(t, false, nil)
		delete(a.inFlight, "op")
		store.known = known
		got, err := a.ControlLive(context.Background(), stopRequest("stop-1"))
		want := seam.LiveDispositionNotFound
		if known {
			want = seam.LiveDispositionAlreadyEnded
		}
		if err != nil || got.Result == nil || got.Result.Disposition != want || !got.Result.NoEffect {
			t.Fatalf("known=%v: want %s, got %+v, %v", known, want, got.Result, err)
		}
		<-store.recorded
		a.live.controlWG.Wait()
	}
}

// A native Stop that cannot be issued still leaves the host operation
// cancelled, and the cause is kept on the record.
func TestStopNativeFailureKeepsLocalCancelAndCause(t *testing.T) {
	for _, applyErr := range []error{errors.New("stale native snapshot"), nil} {
		a, _, _, turn := stopFixture(t, true, staleStopProvider{err: applyErr})
		got, err := a.ControlLive(context.Background(), stopRequest("stop-1"))
		if err != nil || got.Result == nil || !got.Result.LocalCancellationRequested || got.Result.Issued || got.Result.Failure == nil || got.Result.Failure.Source != "provider_snapshot" || turn.Err() == nil {
			t.Fatalf("native failure lost the local cancel or its cause: %+v, %v", got.Result, err)
		}
		close(a.live.invocations["op"].finished)
		a.live.controlWG.Wait()
	}
}

// Who may control is the one check that can refuse a Stop; it refuses before any effect.
func TestStopRefusedActorHasNoEffect(t *testing.T) {
	a, store, op, turn := stopFixture(t, true, nil)
	store.authErr = errors.New("actor is not allowed")
	if _, err := a.ControlLive(context.Background(), stopRequest("stop-1")); err == nil || turn.Err() != nil || op.cancelRequested {
		t.Fatalf("a refused actor must not stop the operation: %v", err)
	}
}
