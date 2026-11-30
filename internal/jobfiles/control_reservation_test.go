package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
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

func TestControlReserveRejectsForgeryAndReleasesCreditAfterFailedWrite(t *testing.T) {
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
	notify()
	token.Close()
	// The failed control write released its credit by itself: nothing waits to be resolved.
	s.controlMu.Lock()
	count, bytes := s.controlCount, s.controlBytes
	s.controlMu.Unlock()
	if count != 0 || bytes != 0 {
		t.Fatalf("failed control write kept its credit: %d %d", count, bytes)
	}
	s.writeJSON = nil
	// Nothing is refused afterwards: the job can be written again at once.
	if err = s.Write(Job{ID: "control", Kind: "command", State: StateRunning, Title: "after failure", Body: after.Body}); err != nil {
		t.Fatalf("write after failed control write: %v", err)
	}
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
}

func TestControlReservePanicReleasesCredit(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "panic-control")
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	rereadStarted := make(chan struct{})
	resumeReread := make(chan struct{})
	var releaseReread sync.Once
	resume := func() { releaseReread.Do(func() { close(resumeReread) }) }
	defer resume()
	settled := make(chan struct{})
	s.writeFailureTestHooks = &writeFailureTestHooks{
		beforeReread: func() {
			close(rereadStarted)
			<-resumeReread
		},
		settled: func() { close(settled) },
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
	select {
	case <-rereadStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("failed-write settlement did not reach its reread")
	}
	s.controlMu.Lock()
	count := s.controlCount
	s.controlMu.Unlock()
	if count != 0 {
		t.Fatalf("panicked control write kept its credit: %d", count)
	}
	resume()
	select {
	case <-settled:
	case <-time.After(5 * time.Second):
		t.Fatal("failed-write settlement did not finish after reread release")
	}
	s.writeJSON = nil
	if other, err := s.TryReserveControlWrite(ctx, before, after); err != nil {
		t.Fatalf("reserve after the panicked write: %v", err)
	} else {
		other.Close()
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
