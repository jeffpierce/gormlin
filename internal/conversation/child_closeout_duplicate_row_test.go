package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed result whose row was written twice keeps its closeout marker
// after a restart: the marker write stores the result as one stamped row, so
// a reload never reads an unstamped copy back as the task's result.
func TestCloseoutMarkerSurvivesReloadOfDuplicatedResultRow(t *testing.T) {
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
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: seam.NewOpaqueID()}}
	if err = s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	if err = s.updateChildJobBody(origin, func(r *childOriginRecord) { r.Results = append(r.Results, obs) }); err != nil {
		t.Fatal(err)
	}
	childCloseoutMu.Lock()
	err = s.markCloseoutRollover(ctx, operation, command)
	childCloseoutMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	job, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Results) != 1 {
		t.Fatalf("job file holds %d result rows, want the 2 written stored as 1", len(rec.Results))
	}
	for i, r := range rec.Results {
		if r.CloseoutRolloverCommandID != command {
			t.Errorf("row %d closeout = %q, want %q", i, r.CloseoutRolloverCommandID, command)
		}
	}
	reloaded := &childState{results: map[seam.OpaqueID]seam.ChildResultObservation{}, progress: map[seam.OpaqueID]childPublicationProgress{},
		published: map[seam.OpaqueID]seam.ChildResultPublication{}, earlier: map[seam.OpaqueID]struct{}{}}
	reloaded.adoptChildRecords(&rec, true)
	if got := reloaded.results[obs.ResultID].CloseoutRolloverCommandID; got != command {
		t.Fatalf("after reload the result's closeout = %q, want %q: the handoff reads as the task result", got, command)
	}
}
