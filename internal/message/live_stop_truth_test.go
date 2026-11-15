package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This store is a local in-memory stub. It has no network or provider calls.
type stopTruthStore struct {
	seam.LiveControlStore
	inv            *liveInvocation
	reserveErr     error
	finished       seam.LiveControlResult
	calls          int
	reservedTarget seam.LiveControlTarget
}

// The fake never opens a socket or provider process. It simulates a native
// participant changing before the provider's reservation callback.
type staleStopProvider struct{ noError bool }

func (staleStopProvider) Snapshot() seam.ProviderLiveState { return seam.ProviderLiveState{} }
func (p staleStopProvider) Apply(context.Context, seam.ProviderLiveCommand, func(context.Context) error) (seam.ProviderLiveResult, error) {
	if p.noError {
		return seam.ProviderLiveResult{Reason: "control_target_stale_or_unavailable"}, nil
	}
	return seam.ProviderLiveResult{Reason: "control_target_stale_or_unavailable"}, errors.New("stale native snapshot")
}

func TestStopNativeSnapshotFailureRetainsBothObservations(t *testing.T) {
	for _, noError := range []bool{false, true} {
		a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
		op := &opState{operationID: "op"}
		target := seam.LiveControlTarget{OperationID: "op"}
		v := &liveInvocation{authority: a, op: op, target: target, stopCommand: "stop"}
		store := &stopTruthStore{inv: v, reserveErr: errors.New("disk unavailable")}
		a.inFlight["op"] = op
		a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
		result := a.applyLiveControl(context.Background(), v, staleStopProvider{noError: noError}, seam.LiveControlCommand{CommandID: "stop", Action: seam.LiveControlStop, Target: target}, target)
		if store.calls != 1 || result.Failure == nil || result.Failure.Message != "disk unavailable" || result.PriorFailure == nil || result.PriorFailure.Source != "provider_snapshot" || result.LocalCancellationRequested {
			t.Fatalf("native and reservation failures not retained: %+v", result)
		}
	}
}

func (s *stopTruthStore) Begin(_ context.Context, r seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	return seam.LiveControlCommand{CommandID: r.CommandID, Action: r.Action, Actor: r.Actor, Target: r.Target, State: seam.LiveControlIntentRecorded}, nil
}
func (s *stopTruthStore) Qualify(_ context.Context, _ seam.LiveControlActor, target seam.LiveControlTarget) (seam.LiveControlTarget, error) {
	s.inv.authority.mu.Lock()
	s.inv.target.ControlGeneration++
	s.inv.target.UsageAttemptID = "attempt-2"
	s.inv.authority.mu.Unlock()
	return target, nil
}
func (s *stopTruthStore) BeforeEffect(_ context.Context, _ seam.LiveControlActor, _ seam.OpaqueID, target seam.LiveControlTarget) error {
	s.calls++
	s.reservedTarget = target
	s.inv.authority.mu.Lock()
	s.inv.target.ControlGeneration++
	s.inv.target.UsageAttemptID = "attempt-3"
	s.inv.authority.mu.Unlock()
	return s.reserveErr
}

type unsafeRetryProvider struct{ issued bool }

func (unsafeRetryProvider) Snapshot() seam.ProviderLiveState { return seam.ProviderLiveState{} }
func (p unsafeRetryProvider) Apply(ctx context.Context, _ seam.ProviderLiveCommand, before func(context.Context) error) (seam.ProviderLiveResult, error) {
	if !p.issued {
		_ = before(ctx)
	}
	return seam.ProviderLiveResult{Reason: "control_target_stale_or_unavailable", Issued: p.issued}, errors.New("native observation")
}
func (s *stopTruthStore) Finish(_ context.Context, _ seam.LiveControlActor, _ seam.OpaqueID, result seam.LiveControlResult) error {
	s.finished = result
	return nil
}

func TestStopFollowsOrdinaryProgressAtReservation(t *testing.T) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	op := &opState{operationID: "op", cancelFunc: cancel}
	target := seam.LiveControlTarget{OperationID: "op", PrincipalID: "p", AcceptedCommandID: "accepted", AcceptedReceiptID: "receipt", BootEpoch: "boot", UsageAttemptID: "attempt-1", ControlGeneration: 1}
	v := &liveInvocation{authority: a, op: op, target: target, finished: make(chan struct{}), ordinary: true}
	store := &stopTruthStore{inv: v}
	a.inFlight["op"] = op
	a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
	result, err := a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "stop", Action: seam.LiveControlStop, Target: target})
	if err != nil || result.Result == nil || !result.Result.LocalCancellationRequested || ctx.Err() == nil {
		t.Fatalf("same operation did not receive cancellation: %+v, %v", result, err)
	}
	if result.Target.UsageAttemptID != "attempt-1" || result.Result.Target.UsageAttemptID != "attempt-1" || store.reservedTarget.UsageAttemptID != "attempt-2" || v.target.UsageAttemptID != "attempt-3" {
		t.Fatalf("original command or current owner identity changed: %+v %+v", result.Target, v.target)
	}
	close(v.finished)
	a.live.controlWG.Wait()
}

func TestStopReservationFailureRetainsRedactedCause(t *testing.T) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	op := &opState{operationID: "op"}
	target := seam.LiveControlTarget{OperationID: "op", AcceptedCommandID: "accepted", AcceptedReceiptID: "receipt", BootEpoch: "boot"}
	v := &liveInvocation{authority: a, op: op, target: target, finished: make(chan struct{})}
	store := &stopTruthStore{inv: v, reserveErr: errors.New("disk unavailable --token=secret-value")}
	a.inFlight["op"] = op
	a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
	got, err := a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "stop", Action: seam.LiveControlStop, Target: target})
	if err != nil || got.Result == nil || got.Result.Reason != "control_reservation_failed" || got.Result.Failure == nil || got.Result.Failure.Source != "reservation" || !strings.Contains(got.Result.Failure.Message, "disk unavailable") || strings.Contains(got.Result.Failure.Message, "secret-value") || op.cancelRequested {
		t.Fatalf("reservation cause or no-effect truth lost: %+v, %v", got, err)
	}
}

func TestStopNativeSnapshotProgressFallsBackToCurrentHost(t *testing.T) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	op := &opState{operationID: "op", cancelFunc: cancel}
	target := seam.LiveControlTarget{OperationID: "op", UsageAttemptID: "attempt"}
	v := &liveInvocation{authority: a, op: op, target: target, stopCommand: "stop"}
	store := &stopTruthStore{inv: v}
	a.inFlight["op"] = op
	a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
	command := seam.LiveControlCommand{CommandID: "stop", Action: seam.LiveControlStop, Target: target}
	result := a.applyLiveControl(context.Background(), v, staleStopProvider{}, command, target)
	if !result.LocalCancellationRequested || result.Issued || result.Failure == nil || result.Failure.Source != "provider_snapshot" || result.Failure.Message != "stale native snapshot" || ctx.Err() == nil {
		t.Fatalf("native stale snapshot did not reach current host: %+v", result)
	}
}

func TestStopDoesNotRetryReservedOrIssuedNativeEffect(t *testing.T) {
	for _, issued := range []bool{false, true} {
		a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
		op := &opState{operationID: "op"}
		target := seam.LiveControlTarget{OperationID: "op"}
		v := &liveInvocation{authority: a, op: op, target: target, stopCommand: "stop"}
		store := &stopTruthStore{inv: v, reserveErr: errors.New("reservation unavailable")}
		a.inFlight["op"] = op
		a.live = &liveControlOwner{store: store, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
		result := a.applyLiveControl(context.Background(), v, unsafeRetryProvider{issued: issued}, seam.LiveControlCommand{CommandID: "stop", Action: seam.LiveControlStop, Target: target}, target)
		want := 1
		if issued {
			want = 0
		}
		if store.calls != want || result.LocalCancellationRequested || result.Failure == nil {
			t.Fatalf("issued=%v: repeated reservation or lost failure: calls=%d result=%+v", issued, store.calls, result)
		}
	}
}
