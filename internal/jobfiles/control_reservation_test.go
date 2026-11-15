package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func controlFixture(t *testing.T, s *Store, id string) (Job, Job) {
	t.Helper()
	at := time.Now().UTC()
	record := seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}, State: seam.JobRunning,
		JobStartIntent: seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "principal", HostID: "host"}}, ControlRevision: 1, CreatedAt: at, UpdatedAt: at}
	body, err := json.Marshal(controlBody{Record: record})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Write(Job{ID: id, Kind: "command", State: StateRunning, CreatedAt: at, Body: body}); err != nil {
		t.Fatal(err)
	}
	before, archived, err := s.ReadRetained(id)
	if err != nil || archived {
		t.Fatalf("read fixture: %v %v", archived, err)
	}
	record.CancelRequested, record.ControlRevision, record.UpdatedAt = true, 2, at.Add(time.Second)
	action := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: record.JobTarget, CommandID: "cmd", ReceiptID: "receipt", ActionOperationID: "op", TraceID: "trace", AdmittedRevision: 2, CreatedAt: at,
		Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal", HostID: "host"}}}, State: seam.JobActionAdmitted, UpdatedAt: at}
	body, err = json.Marshal(controlBody{Record: record, Anchor: &action})
	if err != nil {
		t.Fatal(err)
	}
	after := before
	after.Body = body
	return before, after
}

func TestControlReservePreservesUncertainCreditAndRejectsForgery(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "control")
	forged := after
	var body map[string]any
	if err := json.Unmarshal(forged.Body, &body); err != nil {
		t.Fatal(err)
	}
	body["unrelated"] = "forged"
	forged.Body, _ = json.Marshal(body)
	if token, err := s.TryReserveControlWrite(ctx, before, forged); err == nil || token != nil {
		t.Fatal("generic envelope accepted as control")
	}
	// The normal pool is full; a qualified control has separate bounded credit.
	s.mu.Lock()
	if s.uncertainWrites == nil {
		s.uncertainWrites = make(map[string]*uncertainEnvelope)
	}
	for i := 0; i < maxUncertainWrites; i++ {
		s.uncertainWrites[fmt.Sprintf("fake-%d", i)] = &uncertainEnvelope{}
	}
	s.mu.Unlock()
	if err := s.Write(Job{ID: "ordinary", Kind: "dag", State: StateDone}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("general pool did not refuse: %v", err)
	}
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write error")
	}
	var notify func()
	if err = token.WriteDeferred(&notify); err == nil || notify == nil {
		t.Fatalf("attempt: %v", err)
	}
	if notify != nil {
		notify()
	}
	token.Close()
	s.controlMu.Lock()
	count, bytes := s.controlCount, s.controlBytes
	s.controlMu.Unlock()
	if count != 1 || bytes <= 0 {
		t.Fatalf("uncertain credit lost: %d %d", count, bytes)
	}
	claim, frozen, archived, err := s.ClaimUncertainWrite("control")
	if err != nil || archived || frozen.ID != "control" {
		t.Fatalf("claim: %+v %v %v", frozen, archived, err)
	}
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	guard, err := claim.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	claim.Close()
	s.controlMu.Lock()
	count, bytes = s.controlCount, s.controlBytes
	s.controlMu.Unlock()
	if count != 0 || bytes != 0 {
		t.Fatalf("resolved credit leaked: %d %d", count, bytes)
	}
	s.mu.Lock()
	for i := 0; i < maxUncertainWrites; i++ {
		delete(s.uncertainWrites, fmt.Sprintf("fake-%d", i))
	}
	s.mu.Unlock()
}

func TestControlReserveRejectsChangedPreimageWithoutAttempt(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "stale")
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	changed := before
	changed.Title = "peer change"
	if err = s.Write(changed); err != nil {
		t.Fatal(err)
	}
	var notify func()
	if err = token.WriteDeferred(&notify); !errors.Is(err, ErrFinalizationChanged) || notify != nil {
		t.Fatalf("stale preimage was attempted: %v", err)
	}
	if _, _, _, err = s.ClaimUncertainWrite("stale"); !errors.Is(err, ErrNoUncertainWrite) {
		t.Fatalf("stale write left marker: %v", err)
	}
}

func TestControlReservePanicRetainsExactCredit(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "panic-control")
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := s.TryReserveControlWrite(ctx, before, after); !errors.Is(err, ErrFinalizationBusy) || other != nil {
		token.Close()
		t.Fatalf("duplicate reservation: %v", err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		panic("synthetic control post-write panic")
	}
	var notify func()
	func() {
		defer token.Close()
		defer func() {
			if notify != nil {
				notify()
			}
			if recover() == nil {
				t.Error("expected writer panic")
			}
		}()
		_ = token.WriteDeferred(&notify)
	}()
	s.controlMu.Lock()
	count := s.controlCount
	s.controlMu.Unlock()
	if count != 1 {
		t.Fatalf("panic lost reserved credit: %d", count)
	}
	claim, _, _, err := s.ClaimUncertainWrite("panic-control")
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	guard, err := claim.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	claim.Close()
	s.controlMu.Lock()
	count = s.controlCount
	s.controlMu.Unlock()
	if count != 0 {
		t.Fatalf("resolved panic credit leaked: %d", count)
	}
}

func TestControlReserveFreezesEnvelopeAndEnforcesByteCapacity(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "frozen")
	s.controlMu.Lock()
	s.controlBytes = maxControlReservationBytes - 1
	s.controlMu.Unlock()
	if token, err := s.TryReserveControlWrite(ctx, before, after); !errors.Is(err, ErrControlReserveCapacity) || token != nil {
		t.Fatalf("byte capacity: %v", err)
	}
	s.controlMu.Lock()
	s.controlBytes = 0
	s.controlMu.Unlock()
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	for i := range after.Body {
		after.Body[i] = 'x'
	}
	var notify func()
	if err = token.WriteDeferred(&notify); err != nil {
		t.Fatal(err)
	}
	if notify != nil {
		notify()
	}
	got, archived, err := s.ReadRetained("frozen")
	if err != nil || archived {
		t.Fatalf("read frozen: %v %v", archived, err)
	}
	var body controlBody
	if err = json.Unmarshal(got.Body, &body); err != nil || !body.Record.CancelRequested || body.Anchor == nil || body.Anchor.Receipt.CommandID != "cmd" {
		t.Fatalf("caller mutation changed reserved envelope: %+v %v", body, err)
	}
}

func TestControlReservePreservesTerminalCancelWithoutMutation(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "terminal")
	var old, proposed controlBody
	if err := json.Unmarshal(before.Body, &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(after.Body, &proposed); err != nil {
		t.Fatal(err)
	}
	old.Record.State, old.Record.Outcome = seam.JobTerminal, seam.JobInterrupted
	before.State = StateInterrupted
	before.Body, _ = json.Marshal(old)
	if err := s.Write(before); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	proposed.Record = old.Record
	proposed.Anchor.State = seam.JobActionCompleted
	proposed.Anchor.Receipt.AdmittedRevision = old.Record.ControlRevision
	after = before
	after.Body, _ = json.Marshal(proposed)
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatalf("legitimate terminal cancel refused: %v", err)
	}
	var notify func()
	if err = token.WriteDeferred(&notify); err != nil {
		token.Close()
		t.Fatal(err)
	}
	if notify != nil {
		notify()
	}
	token.Close()
	current, _, err := s.ReadRetained(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	var currentBody controlBody
	if err = json.Unmarshal(current.Body, &currentBody); err != nil || currentBody.Record.CancelRequested || currentBody.Record.ControlRevision != old.Record.ControlRevision || currentBody.Anchor == nil || currentBody.Anchor.State != seam.JobActionCompleted {
		t.Fatalf("terminal cancel changed retained record: %+v %v", currentBody, err)
	}
	proposed.Record.CancelRequested = true
	proposed.Record.ControlRevision++
	proposed.Anchor.Receipt.AdmittedRevision = proposed.Record.ControlRevision
	after = current
	after.Body, _ = json.Marshal(proposed)
	if bad, err := s.TryReserveControlWrite(ctx, current, after); err == nil || bad != nil {
		if bad != nil {
			bad.Close()
		}
		t.Fatal("terminal cancel mutation was accepted")
	}
}
