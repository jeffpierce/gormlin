package message

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A park suspended at shutdown ends this process's segment of the turn as
// held, names the park a restore will pick up, and keeps the provider rounds
// this segment ran apart from the ones a restore carried in. Nothing terminal
// is claimed: the durable operation stays resumable.
func TestSuspendedParkEndsThisProcesssSegment(t *testing.T) {
	w := watchTurns(t)
	a, _ := turnRig(t, w, completes)
	_, turn := diag.StartUnit(context.Background(), a.log, diag.UnitSpec{Kind: turnUnitKind, Module: seam.ModuleMessage, OperationID: "op-parked"})
	now := time.Now()
	job := &dispatchJob{op: &opState{operationID: "op-parked", policyParkID: "park-1", turn: turn},
		usageAttemptIDs: []seam.OpaqueID{"before-restart", "this-process"}, segmentAttemptBase: 1, segmentProviderEffect: true,
		queuedAt: now.Add(-5 * time.Second), pickedAt: now.Add(-4 * time.Second)}
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	if err := a.policyParkWaitCancellation(context.Background(), job); err != errPolicyParkSuspended || job.policySuspendCause != "host_shutdown" {
		t.Fatalf("shutdown wait = %v cause %q, want a suspension for host_shutdown", err, job.policySuspendCause)
	}
	endSuspendedTurn(job, now)
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeHeld || ev.Effect != seam.EffectObserved || ev.MustRecord || ev.OperatorActionable {
		t.Fatalf("outcome %s effect %s must_record %v actionable %v, want held, observed, routine", ev.Outcome, ev.Effect, ev.MustRecord, ev.OperatorActionable)
	}
	if field(ev, "park_id").String() != "park-1" || field(ev, "suspended").String() != "host_shutdown" || ev.Cause.Type != "policy_park_suspended" {
		t.Fatalf("park_id %q suspended %q cause %+v", field(ev, "park_id"), field(ev, "suspended"), ev.Cause)
	}
	counts := map[string]int64{}
	for _, c := range ev.Counts {
		counts[c.Name] = c.N
	}
	if counts["usage_attempts"] != 2 || counts["segment_usage_attempts"] != 1 {
		t.Fatalf("counts %v, want 2 for the operation and 1 for this segment", counts)
	}
	if q, _ := stage(ev, "queue"); q != time.Second {
		t.Fatalf("queue stage %v, want 1s", q)
	}
	if d, _ := stage(ev, "dispatch"); d != 4*time.Second {
		t.Fatalf("dispatch stage %v, want 4s", d)
	}
	w.none(t)
}

// An admission hold records its usage attempt and parks before anything is
// sent: the segment counts the attempt and claims no provider effect.
func TestSuspendedAdmissionHoldClaimsNoProviderEffect(t *testing.T) {
	w := watchTurns(t)
	a, _ := turnRig(t, w, completes)
	_, turn := diag.StartUnit(context.Background(), a.log, diag.UnitSpec{Kind: turnUnitKind, Module: seam.ModuleMessage, OperationID: "op-held"})
	job := &dispatchJob{op: &opState{operationID: "op-held", policyParkID: "park-3", turn: turn},
		usageAttemptIDs: []seam.OpaqueID{"held-at-admission"}, policySuspended: true, policySuspendCause: "host_shutdown"}
	endSuspendedTurn(job, time.Now())
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeHeld || ev.Effect != seam.EffectNone {
		t.Fatalf("outcome %s effect %s, want held with no effect", ev.Outcome, ev.Effect)
	}
}

// A restored segment that ran no provider round of its own claims no effect,
// and a park another owner moved on reads as superseded.
func TestSuspendedParkClaimsOnlyItsOwnEffect(t *testing.T) {
	w := watchTurns(t)
	a, _ := turnRig(t, w, completes)
	_, turn := diag.StartUnit(context.Background(), a.log, diag.UnitSpec{Kind: turnUnitKind, Module: seam.ModuleMessage, OperationID: "op-moved"})
	job := &dispatchJob{op: &opState{operationID: "op-moved", policyParkID: "park-2", turn: turn},
		usageAttemptIDs: []seam.OpaqueID{"before-restart"}, segmentAttemptBase: 1,
		policySuspended: true, policySuspendCause: "owner_changed"}
	endSuspendedTurn(job, time.Now())
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeSuperseded || ev.Effect != seam.EffectNone {
		t.Fatalf("outcome %s effect %s, want superseded with no effect", ev.Outcome, ev.Effect)
	}
}

// Whoever hears that an operation ended can already read its turn event.
func TestTurnEventIsWrittenBeforeOnTerminal(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	seen := make(chan int, 1)
	a.onTerminal = func(seam.OpaqueID) {
		w.mu.Lock()
		seen <- len(w.events)
		w.mu.Unlock()
	}
	if _, err := a.Send(context.Background(), cmd, &fakeSink{}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case n := <-seen:
		if n != 1 {
			t.Fatalf("OnTerminal ran with %d turn events written, want 1", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnTerminal never ran")
	}
}
