package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A capture proceeds on the saved assignment: the process projection is
// refreshed from the job file, and a source the file holds twice keeps its
// last row, instead of the read being refused as changed.
func TestRetainedChildCaptureReadsTheSavedRecord(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin := seam.NewOpaqueID()
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "operation", ReceiptID: "source"}
	first := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "first", ReceiptID: "first-receipt", ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: source}
	last := first
	last.ResultID, last.ReceiptID, last.ResultSequence = "last", "last-receipt", 2
	if err = s.updateChildJobBody(origin, func(rec *childOriginRecord) {
		rec.Command.Title = "the saved title"
		rec.Results = append(rec.Results, first, last)
	}); err != nil {
		t.Fatal(err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.results[first.ResultID] = first
	st.origins[origin] = childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin}, Command: canonicalChildCommand{ChildCreateCommand: seam.ChildCreateCommand{Title: "the stale title"}}}
	st.mu.Unlock()
	changed := false
	command := seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: origin, ProducerRevision: 1, Source: source}
	if err = s.validateRetainedChildCapture(command, &changed); err != nil {
		t.Fatalf("the saved record was refused: %v", err)
	}
	st.mu.Lock()
	title := st.origins[origin].Command.Title
	_, keptFirst := st.results[first.ResultID]
	keptLast := st.results[last.ResultID].ResultID
	st.mu.Unlock()
	if title != "the saved title" {
		t.Fatalf("projection was not refreshed from the job file: %q", title)
	}
	if !changed || keptFirst || keptLast != last.ResultID {
		t.Fatalf("duplicate source rows were not kept as their last saved row: changed=%v first=%v last=%q", changed, keptFirst, keptLast)
	}
}
