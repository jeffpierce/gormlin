package conversation

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func pendingCaptureFixture(id string) (seam.WorkProducerIdentity, seam.ChildResultCaptureCommand, seam.ChildResultObservation, jobfiles.Job, jobfiles.Job) {
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "parent", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "conversation"}
	source := seam.ChildResultSource{Kind: childSourceAdmission, OperationID: "operation-" + seam.OpaqueID(id), ReceiptID: "source-" + seam.OpaqueID(id), DecisionCommandID: "decision-" + seam.OpaqueID(id)}
	command := seam.ChildResultCaptureCommand{CommandID: "command-" + seam.OpaqueID(id), ChildWorkOriginID: "origin-" + seam.OpaqueID(id), ProducerRevision: 1, Source: source}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result-" + seam.OpaqueID(id), ReceiptID: "receipt-" + seam.OpaqueID(id), ResultSequence: 1, ChildWorkOriginID: command.ChildWorkOriginID, Producer: producer, Source: source, Outcome: seam.OutcomeFailed, Error: &seam.TypedError{Message: "saved reason"}}
	old := jobfiles.Job{ID: string(command.ChildWorkOriginID), Kind: childJobKind, State: jobfiles.StateRunning, CreatedAt: time.Now().UTC(), Body: []byte("{\n  \"before\": true\n}")}
	next := old
	next.UpdatedAt, next.Body = time.Now().UTC(), []byte("{\n  \"after\": true\n}")
	return producer, command, obs, old, next
}

func TestPendingChildCaptureFreezesIdentityAndSerializesRetry(t *testing.T) {
	dir := t.TempDir()
	h1, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := (&Store{homes: h1}).childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	otherRoot, err := (&Store{homes: h2}).childCapturePendingRoot()
	if err != nil || root != otherRoot {
		t.Fatalf("shared root %q %q: %v", root, otherRoot, err)
	}
	if _, err := NewStore(h1, nil).children(); err != nil {
		t.Fatal(err)
	}
	producer, command, obs, old, next := pendingCaptureFixture("one")
	lease, err := reservePendingChildCapture(root, producer, command, obs, old, next, true)
	if err != nil {
		t.Fatal(err)
	}
	obs.Error.Message = "changed caller memory"
	old.Body[2], next.Body[2] = 'x', 'x'
	saved, err := lease.snapshot()
	if err != nil || saved.Observation.Error.Message != "saved reason" || string(saved.Expected.Body) != "{\n  \"before\": true\n}" || string(saved.Attempted.Body) != "{\n  \"after\": true\n}" {
		t.Fatalf("frozen snapshot changed: %+v %v", saved, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, _, err := claimPendingChildCapture(ctx, root, producer, command)
		done <- err
	}()
	<-started
	if _, found, err := tryClaimPendingChildCapture(context.Background(), root, producer, command); !found || err == nil {
		t.Fatalf("busy inner check: found=%v err=%v", found, err)
	}
	cancel()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	lease.release() // simulated uncertain write: keep identity, never infer absence
	alias := command
	alias.CommandID = "alias"
	retry, found, err := claimPendingChildCapture(context.Background(), otherRoot, producer, alias)
	if err != nil || !found {
		t.Fatalf("alias did not claim pending: %v %v", found, err)
	}
	defer retry.finishNoEffect()
	retained, err := retry.snapshot()
	if err != nil || retained.Observation.ResultID != saved.Observation.ResultID || retained.Observation.ReceiptID != saved.Observation.ReceiptID || retained.Attempted.UpdatedAt != saved.Attempted.UpdatedAt {
		t.Fatalf("retry lost exact observation: %+v %v", retained, err)
	}
	changed := command
	changed.ProducerRevision++
	if _, _, err = claimPendingChildCapture(context.Background(), root, producer, changed); err == nil {
		t.Fatal("same command accepted changed revision")
	}
	changed = command
	changed.CommandID, changed.Source.ReceiptID = "other-command", "other-source"
	if _, _, err = claimPendingChildCapture(context.Background(), root, producer, changed); err == nil {
		t.Fatal("another source bypassed pending origin")
	}
	changed = command
	changed.ChildWorkOriginID = "other-origin"
	if _, _, err = claimPendingChildCapture(context.Background(), root, producer, changed); err == nil {
		t.Fatal("same command was reused for another origin")
	}
}

func TestPendingChildCaptureCapacityDoesNotEvict(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	if _, err = store.children(); err != nil {
		t.Fatal(err)
	}
	root, err := store.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	var commands []seam.ChildResultCaptureCommand
	var producer seam.WorkProducerIdentity
	defer func() {
		for _, command := range commands {
			lease, found, _ := claimPendingChildCapture(context.Background(), root, producer, command)
			if found {
				lease.finishNoEffect()
			}
		}
	}()
	for i := 0; i < maxPendingChildCaptures; i++ {
		var command seam.ChildResultCaptureCommand
		var obs seam.ChildResultObservation
		var old, next jobfiles.Job
		producer, command, obs, old, next = pendingCaptureFixture(fmt.Sprint(i))
		lease, err := reservePendingChildCapture(root, producer, command, obs, old, next, true)
		if err != nil {
			t.Fatal(err)
		}
		commands = append(commands, command)
		lease.release()
	}
	producer, command, obs, old, next := pendingCaptureFixture("overflow")
	if _, err := reservePendingChildCapture(root, producer, command, obs, old, next, true); err == nil {
		t.Fatal("pending capacity accepted another capture")
	}
	lease, found, err := claimPendingChildCapture(context.Background(), root, producer, commands[0])
	if err != nil || !found {
		t.Fatalf("old pending capture was evicted: found=%v err=%v", found, err)
	}
	lease.release()
}

func TestPendingChildCaptureBlocksUnconfirmedVisibility(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	h, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	producerID, command, obs, _, _ := pendingCaptureFixture("visibility")
	admission := seam.ChildAdmission{WorkOriginID: command.ChildWorkOriginID, OperationID: "admission", Producer: producerID,
		Source: seam.ConversationCoordinate{ConversationID: producerID.ConversationID, StandingAgentID: producerID.StandingAgentID},
		Child:  seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker"}}
	admission.Destination = admission.Source
	record := childOriginRecord{Admission: admission}
	if err = s.saveChildOrigin(record); err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, producerID, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read(string(command.ChildWorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	next := jobfiles.PrepareActiveReplacement(job)
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	lease, err := reservePendingChildCapture(root, producerID, command, obs, job, next, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.finishNoEffect() // fixture does not attempt the replacement
	if _, err = s.ReadPendingChildResults(ctx, producer, 0, 25); err == nil {
		t.Fatal("pending page hid unconfirmed capture")
	}
	if _, err = readChildResult(ctx, producer, obs.ResultID); err == nil {
		t.Fatal("unconfirmed result appeared absent")
	}
	if err = s.JobRestored(job); err == nil {
		t.Fatal("job restoration ignored pending capture")
	}
	if err = s.restoreChildAssignment(ctx, record); err == nil {
		t.Fatal("retained adoption ignored pending capture")
	}
	h2, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := NewStore(h2, nil)
	otherState, err := other.children()
	if err != nil {
		t.Fatalf("same-root store could not reuse the loaded projection: %v", err)
	}
	firstState, err := s.children()
	if err != nil || otherState != firstState {
		t.Fatalf("same-root store did not share the owner projection: %v", err)
	}
	lease.finishNoEffect()
	if _, err = other.children(); err != nil {
		t.Fatalf("resolved job did not become readable: %v", err)
	}
	if page, err := s.ReadPendingChildResults(ctx, producer, 0, 25); err != nil || len(page.Results) != 0 {
		t.Fatalf("resolved page: %+v %v", page, err)
	}
}
