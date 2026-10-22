package managedbroker

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

// Admission-only construction regression: no process or provider is involved.
// A cancelled/failed durable reservation must not create a native stop effect.
func TestLiveStopReservationFailureLeavesTargetUntouched(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "op", ThreadID: "thread"})
	p.turn, p.turnIssued = "turn", true
	if err := p.QualifyLiveControl(seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	state := p.Snapshot()
	result, err := p.Apply(ctx, seam.ProviderLiveCommand{CommandID: "stop", Expected: state, Action: seam.ProviderLiveStop}, func(context.Context) error {
		// Snapshot reentrancy also verifies BeforeEffect holds no broker lock.
		if p.Snapshot().ParticipantID != state.ParticipantID {
			t.Fatal("participant changed")
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || result.Issued || p.interrupt != nil || p.live.stopRequested || p.closing || p.live.pins != 0 {
		t.Fatal("control caller cancellation mutated target or leaked reservation")
	}
	called := false
	_, err = p.Apply(context.Background(), seam.ProviderLiveCommand{CommandID: "stale", Expected: state, Action: seam.ProviderLiveStop}, func(context.Context) error { called = true; return nil })
	if err == nil || called {
		t.Fatal("stale revision reached effect reservation")
	}
}

func TestLiveCapabilitiesRequireQualificationAndKeepStopIndependent(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	p.turn, p.turnIssued = "turn", true
	initial := p.Snapshot()
	if initial.CanSteer || !initial.CanInterrupt || initial.Phase != seam.ProviderLivePendingTurn {
		t.Fatal("unqualified turn advertised native steer")
	}
	if err := p.QualifyLiveControl(seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}); err != nil {
		t.Fatal(err)
	}
	live := p.Snapshot()
	if !live.CanSteer || live.Revision <= initial.Revision {
		t.Fatal("qualified turn not published")
	}
	p.live.steerBusy = true
	busy := p.Snapshot()
	if busy.CanSteer || !busy.CanInterrupt || busy.Revision <= live.Revision {
		t.Fatal("pending steer blocked priority stop")
	}
	busy.Session.ProviderTurnID = "replacement"
	if p.Snapshot().Session.ProviderTurnID != "turn" {
		t.Fatal("snapshot aliased mutable owner identity")
	}
	p.RevokeLiveControl()
	if p.Snapshot().CanInterrupt || p.Snapshot().CanSteer {
		t.Fatal("revoked registration retained capability")
	}
}

func TestLiveStopCleanupRefusesSuccessor(t *testing.T) {
	b := ownershipFixture()
	original := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "original", ThreadID: "thread"})
	original.turn, original.turnIssued = "original-turn", true
	stop := participantFixture(t, b, Spec{Kind: "stop", OperationID: "original", ThreadID: "thread", TurnID: "original-turn"})
	stop.interruptIssued = true
	successor := &Participant{broker: b, spec: Spec{Kind: "dispatch", OperationID: "successor"}, thread: "thread", turn: "successor-turn"}
	b.threads["thread"] = successor
	if err := stop.reconcile(); err == nil || successor.interrupt != nil || stop.interrupt != nil {
		t.Fatal("stale cleanup reached a successor interrupt owner")
	}
	if err := stop.Close(); err == nil || b.fences["thread"] || successor.interrupt != nil {
		t.Fatal("stale stop release fenced or interrupted its successor")
	}
	delete(b.threads, "thread")
	if err := stop.reconcile(); err == nil || stop.interrupt != nil {
		t.Fatal("missing live owner became a standalone stop")
	}
	historical := &Participant{broker: b, spec: Spec{Kind: "stop"}, thread: "historical", turn: "saved"}
	if owner, err := historical.interruptOwnerLocked(); err != nil || owner != historical {
		t.Fatal("standalone recovery stop lost its own owner")
	}
}
