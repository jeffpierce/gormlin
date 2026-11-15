package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCloseoutWaitsForUnconfirmedCapture(t *testing.T) {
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
	// The write happened; retain its pending identity to model an absent acknowledgement.
	lease.release()
	result := make(chan error, 1)
	go func() {
		childCloseoutMu.Lock()
		defer childCloseoutMu.Unlock()
		result <- s.markCloseoutRollover(ctx, operation, rollover)
	}()
	if err = <-result; err == nil {
		t.Fatal("closeout accepted unconfirmed capture")
	}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].CloseoutRolloverCommandID != "" {
		t.Fatalf("unconfirmed result mutated: %+v", rec.Results)
	}
	if err = s.reconcilePendingChildCapture(ctx, root, producer, cmd); err != nil {
		t.Fatalf("exact pending replacement did not reconcile: %v", err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	projected, found := st.results[obs.ResultID]
	st.mu.Unlock()
	if !found || projected.ReceiptID != obs.ReceiptID || checkPendingChildCaptureOrigin(root, origin) != nil {
		t.Fatal("reconciliation did not project and release the exact result")
	}
	childCloseoutMu.Lock()
	err = s.markCloseoutRollover(ctx, operation, rollover)
	childCloseoutMu.Unlock()
	if err != nil {
		t.Fatalf("closeout did not resume after exact confirmation: %v", err)
	}
	job, err = h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].ResultID != obs.ResultID || rec.Results[0].ReceiptID != obs.ReceiptID || rec.Results[0].CloseoutRolloverCommandID != rollover {
		t.Fatalf("confirmed result identity or closeout changed: %+v", rec.Results)
	}
}
