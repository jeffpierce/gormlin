package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A capture whose job write returned leaves nothing pending: closeout for its
// operation goes ahead as soon as the result is in the child state, with no
// reconciliation step in between.
func TestCloseoutProceedsOnceTheCaptureWriteReturned(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin, operation, rollover := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: seam.NewOpaqueID()}
	cmd := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ChildWorkOriginID: origin, ProducerRevision: 1, Source: source}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1, ChildWorkOriginID: origin, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: source}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, producer, cmd, obs, hold)
	childCloseoutMu.Unlock()
	if err != nil || lease == nil {
		t.Fatalf("capture replacement: %v", err)
	}
	lease.finishDetached() // the capture finishes its lease once the result is in child state
	if err = checkPendingChildCaptureOrigin(root, origin); err != nil {
		t.Fatalf("a returned capture write is still pending: %v", err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.results[obs.ResultID] = obs
	st.mu.Unlock()
	childCloseoutMu.Lock()
	err = s.markCloseoutRollover(ctx, operation, rollover)
	childCloseoutMu.Unlock()
	if err != nil {
		t.Fatalf("closeout was held after the capture write returned: %v", err)
	}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].ResultID != obs.ResultID || rec.Results[0].ReceiptID != obs.ReceiptID || rec.Results[0].CloseoutRolloverCommandID != rollover {
		t.Fatalf("result identity or closeout changed: %+v", rec.Results)
	}
}
