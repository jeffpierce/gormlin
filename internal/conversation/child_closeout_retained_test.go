package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCloseoutScansArchivedRetainedResults(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin, operation, command := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	if err := s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: seam.NewOpaqueID()}}
	if err := s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	s.settleChildJob(origin, "done", "")
	if err := h.Jobs.Archive(string(origin)); err != nil {
		t.Fatal(err)
	}
	if err := s.JobDropped(string(origin), false); err != nil {
		t.Fatal(err)
	}
	damaged := filepath.Join(root, "jobs", "child", "damaged.json")
	if err := os.WriteFile(damaged, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	childCloseoutMu.Lock()
	err = s.markCloseoutRollover(ctx, operation, command)
	childCloseoutMu.Unlock()
	if err == nil {
		t.Fatal("unreadable retained evidence was treated as absence")
	}
	job, archived, err := h.Jobs.ReadRetained(string(origin))
	var rec childOriginRecord
	if err != nil || !archived || json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].CloseoutRolloverCommandID != "" {
		t.Fatalf("failed strict scan modified the archived result: %+v %v", rec.Results, err)
	}
	quarantine := filepath.Join(root, "damaged-evidence.fixture")
	if err = os.Rename(damaged, quarantine); err != nil {
		t.Fatal(err)
	}
	childJobMu.Lock()
	done := make(chan error, 1)
	go func() {
		childCloseoutMu.Lock()
		defer childCloseoutMu.Unlock()
		done <- s.markCloseoutRollover(ctx, operation, command)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		verification, verifyErr := h.Jobs.BeginDeleteVerification(string(origin))
		if verifyErr != nil {
			break
		}
		verification.Cancel()
		if time.Now().After(deadline) {
			childJobMu.Unlock()
			t.Fatalf("archived closeout did not register before writing: %v", <-done)
		}
		runtime.Gosched()
	}
	childJobMu.Unlock()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	reopened, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	job, archived, err = reopened.Jobs.ReadRetained(string(origin))
	if err != nil || !archived || json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].CloseoutRolloverCommandID != command {
		t.Fatalf("archived closeout did not survive cold read: %+v %v", rec.Results, err)
	}
	data, err := os.ReadFile(quarantine)
	if err != nil || string(data) != "{broken" {
		t.Fatalf("damaged evidence was not preserved: %q %v", data, err)
	}
}

// A completed result that only this process holds (its job file write did not
// land) is saved with its closeout marker when the rollover starts, so the
// background retry that may still hold it cannot write it unstamped. A child
// with no job file at all has nothing to close.
func TestCloseoutSavesProjectedResultWithItsMarker(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	operation, rollover, origin := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin}}); err != nil {
		t.Fatal(err)
	}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: origin, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: seam.NewOpaqueID()}}
	orphan := obs
	orphan.ResultID, orphan.ChildWorkOriginID = seam.NewOpaqueID(), seam.NewOpaqueID()
	st.mu.Lock()
	st.results[obs.ResultID] = obs
	st.results[orphan.ResultID] = orphan
	st.mu.Unlock()
	childCloseoutMu.Lock()
	err = s.markCloseoutRollover(ctx, operation, rollover)
	childCloseoutMu.Unlock()
	if err != nil {
		t.Fatalf("closeout with a memory-only result: %v", err)
	}
	if got, marked := s.ChildResultCloseoutRollover(obs.ResultID); !marked || got != rollover {
		t.Fatalf("projection marker: %s %v", got, marked)
	}
	if _, marked := s.ChildResultCloseoutRollover(orphan.ResultID); marked {
		t.Fatal("a result of a child with no job file was published as a closeout")
	}
	job, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil || len(rec.Results) != 1 || rec.Results[0].ResultID != obs.ResultID || rec.Results[0].CloseoutRolloverCommandID != rollover {
		t.Fatalf("saved row: %+v %v", rec.Results, err)
	}
	// The retry that held the unstamped copy finds the row and writes nothing.
	if written, err := s.persistChildResult(ctx, obs); err != nil || written {
		t.Fatalf("retry after closeout: written=%v err=%v", written, err)
	}
}
