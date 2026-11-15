package jobs

import (
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func actionFixture(t *testing.T) (*homes.Homes, *Store, seam.JobRecord) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	a, err := s.Admit(context.Background(), seam.JobStartIntent{Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	return h, s, a.Job
}

func TestActionJournalPagesReplayAndArchive(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	var first seam.JobAction
	for i := 0; i < 41; i++ {
		command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: seam.OpaqueID(fmt.Sprintf("cancel-%03d", i)), ExpectedRevision: 1}
		result, err := s.AdmitCancel(ctx, command)
		if err != nil {
			t.Fatalf("cancel %d: %v", i, err)
		}
		if i == 0 {
			first = result.Action
		}
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || len(page.Actions) != 10 || page.NextCursor == "" {
		t.Fatalf("first page %+v: %v", page, err)
	}
	if page.Actions[0].Receipt.CommandID != "cancel-040" {
		t.Fatalf("latest=%s", page.Actions[0].Receipt.CommandID)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "later", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	older, err := s.ActionPage(ctx, job.JobTarget, page.NextCursor, 10)
	if err != nil || len(older.Actions) != 10 || older.Actions[0].Receipt.CommandID != "cancel-030" {
		t.Fatalf("older %+v: %v", older, err)
	}
	if len(s.actions[job.JobTarget]) != 0 {
		t.Fatal("history was retained in memory")
	}
	if err = s.withActions(job.JobTarget, func(dir string) error { return os.Remove(actionIndexPath(dir, "cancel-000")) }); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "cancel-000", ExpectedRevision: 2}); err == nil {
		t.Fatal("changed replay accepted after older index loss")
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "cancel-000", ExpectedRevision: 1})
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != first.Receipt.ReceiptID {
		t.Fatalf("replay %+v: %v", replay, err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "cancel-000", ExpectedRevision: 2}); err == nil {
		t.Fatal("changed replay accepted")
	}
	if _, err = s.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{Outcome: seam.JobCancelled, ReasonCode: "cancelled", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(job.JobID)); err != nil {
		t.Fatal(err)
	}
	if page, err = s.ActionPage(ctx, job.JobTarget, "", 10); err != nil || len(page.Actions) != 10 {
		t.Fatalf("archived page %+v: %v", page, err)
	}
	if err = h.Jobs.Unarchive(string(job.JobID)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActionPage(ctx, job.JobTarget, "", 10); err != nil {
		t.Fatal(err)
	}
}

func TestActionJournalDetachBeyondFormerLimit(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	b, err := s.load(job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	waiter := seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: job.JobTarget, WaiterID: "waiter"}, Revision: 1}, State: seam.JobWaiterAttached}
	b.Waiter = &waiter
	if err = s.save(b); err != nil {
		t.Fatal(err)
	}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal", HostID: "host"}}
	command := seam.JobDetachCommand{CommandID: "detach-first", Target: waiter.JobWaiterTarget, Actor: actor}
	first, err := s.TransferWaiter(ctx, command, job.Owner)
	if err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replayed, err := s.TransferWaiter(ctx, command, job.Owner)
	if err != nil || replayed.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID {
		t.Fatalf("detach replay %+v: %v", replayed, err)
	}
	changed := command
	changed.Target.Revision++
	if _, err = s.TransferWaiter(ctx, changed, job.Owner); err == nil {
		t.Fatal("changed detach replay accepted")
	}
	b, err = s.load(job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	b.Record.State, b.Record.Outcome = seam.JobTerminal, seam.JobInterrupted
	b.Waiter.State = seam.JobWaiterTerminal
	if err = s.save(b); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		command.CommandID = seam.OpaqueID(fmt.Sprintf("terminal-detach-%03d", i))
		if _, err = s.TransferWaiter(ctx, command, job.Owner); err != nil {
			t.Fatalf("detach %d: %v", i, err)
		}
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 100)
	if err != nil || len(page.Actions) != 41 {
		t.Fatalf("detach history=%d: %v", len(page.Actions), err)
	}
}

func TestActionJournalIndexRecoveryAndPartialArchive(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	orphan := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, CommandID: "orphan", ReceiptID: "orphan-receipt", ExpectedRevision: 1}, State: seam.JobActionAdmitted}
	if err := s.withActions(job.JobTarget, func(dir string) error {
		return writeActionIndex(dir, actionJournalRecord{Phase: "prepared", Action: orphan})
	}); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "orphan", ExpectedRevision: 2}); err == nil {
		t.Fatal("changed orphan command was accepted")
	}
	admitted, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "orphan", ExpectedRevision: 1})
	if err != nil || admitted.Replayed {
		t.Fatalf("orphan retry %+v: %v", admitted, err)
	}
	// Simulate a committed journal append whose lookup index did not land.
	if err = s.withActions(job.JobTarget, func(dir string) error {
		return writeActionIndex(dir, actionJournalRecord{Phase: "prepared", Action: admitted.Action})
	}); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "orphan", ExpectedRevision: 1})
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != admitted.Action.Receipt.ReceiptID {
		t.Fatalf("index recovery %+v: %v", replay, err)
	}
	if err = s.withActions(job.JobTarget, func(dir string) error { return os.Remove(actionIndexPath(dir, "orphan")) }); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replay, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "orphan", ExpectedRevision: 1})
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != admitted.Action.Receipt.ReceiptID {
		t.Fatalf("missing last index recovery %+v: %v", replay, err)
	}
	// The sidecar moved but its envelope did not: the next Archive completes it.
	if _, err = s.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{Outcome: seam.JobCancelled, ReasonCode: "cancelled", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	if err = h.Files.Move(jobfiles.Folder+"/"+string(job.JobID)+jobfiles.CommandActionsExt, jobfiles.ArchiveFolder+"/"+string(job.JobID)+jobfiles.CommandActionsExt); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(job.JobID)); err != nil {
		t.Fatal(err)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || len(page.Actions) != 1 || page.Actions[0].Receipt.ReceiptID != admitted.Action.Receipt.ReceiptID {
		t.Fatalf("partial archive page %+v: %v", page, err)
	}
	if err = h.Jobs.Delete(string(job.JobID), "operator"); err != nil {
		t.Fatal(err)
	}
}

type pausedActionReader struct {
	source          io.Reader
	started, resume chan struct{}
	paused          bool
}

func (r *pausedActionReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	if !r.paused {
		r.paused = true
		close(r.started)
		<-r.resume
	}
	return n, err
}

func TestActionHistoryScanDoesNotBlockStop(t *testing.T) {
	ctx := context.Background()
	_, s, job := actionFixture(t)
	if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "first"}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	b, err := s.loadRetained(job.JobTarget)
	if err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	size, err := s.actionSnapshotSize(job.JobTarget, b.ActionAnchor != nil)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reader := &pausedActionReader{source: &actionSnapshot{store: s, target: job.JobTarget, size: size}, started: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan error, 1)
	go func() {
		finished <- scanActionReader(reader, job.JobTarget, func(_ int64, _ actionJournalRecord) error { return nil })
	}()
	<-reader.started
	stop := make(chan error, 1)
	go func() {
		_, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "while-reading"})
		stop <- err
	}()
	select {
	case err := <-stop:
		if err != nil {
			close(reader.resume)
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(reader.resume)
		t.Fatal("Stop waited for a paused history scan")
	}
	close(reader.resume)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestActionReplayKeepsOriginalEndpointProvenance(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "same-command", ExpectedRevision: 1,
		Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h", EndpointID: "old"}, OperationID: "op", ToolCallID: "tool"}}
	first, err := s.AdmitCancel(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	command.Actor.Endpoint.EndpointID = "new"
	replay, err := s.AdmitCancel(ctx, command)
	if err != nil || !replay.Replayed || replay.Action.Receipt.Actor.Endpoint.EndpointID != "old" || replay.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID {
		t.Fatalf("endpoint replay %+v: %v", replay, err)
	}
	command.Actor.ToolCallID = "different"
	if _, err = s.AdmitCancel(ctx, command); err == nil {
		t.Fatal("changed actor semantics accepted")
	}
}
