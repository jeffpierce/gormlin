package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildResultSequenceIncludesArchivedAfterColdRebuild(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent", HeadID: "head"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent", HeadID: "child-head"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	first, second := seam.NewOpaqueID(), seam.NewOpaqueID()
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "archived-result", ReceiptID: "archived-receipt", ResultSequence: 7, ChildWorkOriginID: first, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "old-operation", ReceiptID: "old-source"}}
	for _, id := range []seam.OpaqueID{first, second} {
		adm := seam.ChildAdmission{WorkOriginID: id, OperationID: seam.NewOpaqueID(), Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
		if err = s.saveChildOrigin(childOriginRecord{Admission: adm}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	if err = s.settleChildJob(first, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(first)); err != nil {
		t.Fatal(err)
	}
	if err = s.JobDropped(string(first), false); err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the loss of the process projection; retained files remain intact.
	childStates.mu.Lock()
	delete(childStates.byRoot, root)
	delete(childStates.byStore, s)
	childStates.mu.Unlock()
	cold := NewStore(h, nil)
	producer, err := cold.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	stop, err := cold.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: second, ProducerRevision: 1})
	if err != nil || stop.Stop == nil {
		t.Fatalf("stop: %+v %v", stop, err)
	}
	got, err := cold.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: second, ProducerRevision: 1, Source: seam.ChildResultSource{Kind: childSourceStop, OperationID: stop.Stop.OperationID, ReceiptID: stop.Stop.ReceiptID}})
	if err != nil || got.ResultSequence <= obs.ResultSequence {
		t.Fatalf("capture sequence: %+v %v", got, err)
	}
	job, archived, err := h.Jobs.ReadRetained(string(first))
	if err != nil || !archived {
		t.Fatalf("archived: %v %v", archived, err)
	}
	var retained childOriginRecord
	if json.Unmarshal(job.Body, &retained) != nil || len(retained.Results) != 1 || retained.Results[0].ResultSequence != 7 {
		t.Fatal("archived observation changed")
	}
}

// Saved results an earlier version wrote with a duplicated or a missing
// sequence are read as they are: ordering starts above every sequence saved,
// result pages read, and a new result is numbered above them all.
func TestChildResultSequenceReadsEarlierRecordsAsTheyAre(t *testing.T) {
	for _, scenario := range []string{"duplicate", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			h, err := homes.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := NewStore(h, nil)
			parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
			child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
			identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
			for i, id := range []seam.OpaqueID{"one", "two"} {
				obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.OpaqueID("result-" + string(id)), ReceiptID: "receipt", ResultSequence: 4, ChildWorkOriginID: id, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "operation", ReceiptID: seam.OpaqueID("source-" + string(id))}}
				if scenario == "invalid" && i == 1 {
					obs.ResultSequence = 0
				}
				if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: id, Producer: identity, Child: child, Destination: parent}, Results: []seam.ChildResultObservation{obs}}); err != nil {
					t.Fatal(err)
				}
			}
			st, err := s.children()
			if err != nil {
				t.Fatal(err)
			}
			if err = s.prepareChildResultSequence(ctx, st); err != nil {
				t.Fatalf("%s records refused ordering: %v", scenario, err)
			}
			st.mu.Lock()
			ready, next := st.resultSeqReady, st.resultSeq
			st.mu.Unlock()
			if !ready || next < 4 {
				t.Fatalf("ordering ready=%v from %d, want above every saved sequence", ready, next)
			}
			producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ReadPendingChildResults(ctx, producer, 0, 1); err != nil {
				t.Fatalf("%s records refused the result page: %v", scenario, err)
			}
		})
	}
}
