package conversation

import (
	"context"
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

// A capture is registered only while its job write runs. While it runs a second
// claim for the same origin sees it busy; once the write returns (success,
// failure or panic) nothing is left registered.
func TestPendingChildCaptureIsRegisteredOnlyWhileTheWriteRuns(t *testing.T) {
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
	if _, found, err := tryClaimPendingChildCapture(context.Background(), root, producer, command); !found || err == nil {
		t.Fatalf("busy check: found=%v err=%v", found, err)
	}
	if checkPendingChildCaptureOrigin(root, command.ChildWorkOriginID) == nil {
		t.Fatal("a write in flight was not visible")
	}
	lease.release()
	if checkPendingChildCaptureOrigin(root, command.ChildWorkOriginID) != nil {
		t.Fatal("a finished capture stayed registered")
	}
	if _, found, err := tryClaimPendingChildCapture(context.Background(), root, producer, command); found || err != nil {
		t.Fatalf("finished capture still claimable: found=%v err=%v", found, err)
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
	var leases []*childCapturePendingLease
	var producer seam.WorkProducerIdentity
	defer func() {
		for _, lease := range leases {
			lease.release()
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
		leases = append(leases, lease)
	}
	producer, command, obs, old, next := pendingCaptureFixture("overflow")
	if _, err := reservePendingChildCapture(root, producer, command, obs, old, next, true); err == nil {
		t.Fatal("pending capacity accepted another capture")
	}
	if checkPendingChildCaptureOrigin(root, commands[0].ChildWorkOriginID) == nil {
		t.Fatal("old pending capture was evicted")
	}
}

func TestPendingChildCaptureHidesAResultWhileItsWriteRuns(t *testing.T) {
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
	defer lease.release() // fixture does not attempt the replacement
	if _, err = s.ReadPendingChildResults(ctx, producer, 0, 25); err == nil {
		t.Fatal("pending page hid unconfirmed capture")
	}
	if _, err = readChildResult(ctx, producer, obs.ResultID); err == nil {
		t.Fatal("unconfirmed result appeared absent")
	}
	if err = s.JobRestored(job); err == nil {
		t.Fatal("job restoration ignored pending capture")
	}
	if _, err = s.restoreChildAssignment(ctx, record); err == nil {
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
	lease.release()
	if _, err = other.children(); err != nil {
		t.Fatalf("resolved job did not become readable: %v", err)
	}
	if page, err := s.ReadPendingChildResults(ctx, producer, 0, 25); err != nil || len(page.Results) != 0 {
		t.Fatalf("resolved page: %+v %v", page, err)
	}
}
