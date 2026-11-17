package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A publication receipt an earlier version wrote without publication progress
// is read as the publication it records: the result is settled and not
// pending, the worker list carries no delivery error, and publishing it again
// answers with that receipt without a wake or an inbox item.
func TestLegacyChildPublicationReceiptIsReadAsDelivered(t *testing.T) {
	ctx := context.Background()
	s, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("p", "parent-op", "placeholder")})
	parent, err := createRootWithTitleSource(ctx, "parent-agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	origin := rosterFixtureID(t, 0)
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Admission.Producer.ConversationID = parent.ConversationID
	rec.Admission.Source = parent
	rec.Admission.Destination = parent
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "legacy-result", ReceiptID: "result-receipt", ResultSequence: 1, ChildWorkOriginID: origin,
		Producer: rec.Admission.Producer, Parent: parent, Child: rec.Admission.Child, Outcome: seam.OutcomeCompleted, Response: &seam.Content{Blocks: seam.TextContent("done").Blocks},
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "legacy-source-operation", ReceiptID: "legacy-source-receipt"}}
	pub := seam.ChildResultPublication{ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: seam.WakeAdmission{WorkOriginID: "legacy-wake", Producer: obs.Producer, Source: parent, Destination: parent, ParentWorkOriginID: &origin}}
	rec.Results, rec.Publications = []seam.ChildResultObservation{obs}, []seam.ChildResultPublication{pub}
	job.Body, _ = json.Marshal(rec)
	job.State = jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if !s.ChildResultSettled(obs.ResultID) || s.ChildOriginWaiting(origin) != 0 {
		t.Fatalf("legacy receipt not read as delivered: settled=%v waiting=%d", s.ChildResultSettled(obs.ResultID), s.ChildOriginWaiting(origin))
	}
	producer, err := s.NewWorkProducer(ctx, obs.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.ReadPendingChildResults(ctx, producer, 0, 1)
	if err != nil || len(pending.Results) != 0 {
		t.Fatalf("delivered result listed as pending: %+v %v", pending, err)
	}
	page, err := s.ReadWorkerRoster(ctx, "p", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range page.Rows {
		if row.WorkOriginID == origin && row.Error != nil {
			t.Fatalf("worker list shows a delivery error: %+v", row.Error)
		}
	}
	f := s.flight()
	f.mu.Lock()
	wakesBefore, inboxBefore := len(f.wakes), len(f.inbox)
	f.mu.Unlock()
	command := seam.ChildResultPublishCommand{CommandID: "retry-publication", ProducerRevision: 1, ResultID: obs.ResultID, Parent: parent, ExpectedConfigRevision: 1}
	got, err := s.PublishChildResult(ctx, producer, command)
	if err != nil || got.ResultID != pub.ResultID || got.Wake.WorkOriginID != pub.Wake.WorkOriginID {
		t.Fatalf("publication did not answer with the receipt: %+v %v", got, err)
	}
	f.mu.Lock()
	wakesAfter, inboxAfter := len(f.wakes), len(f.inbox)
	f.mu.Unlock()
	if wakesAfter != wakesBefore || inboxAfter != inboxBefore {
		t.Fatal("a delivered result was sent to its parent again")
	}
}

// The one rule for whether a result's delivery is owed reads the records as
// they are written.
func TestChildPublicationSettledReadsRecordsAsTheyAre(t *testing.T) {
	st := &childState{progress: map[seam.OpaqueID]childPublicationProgress{}, published: map[seam.OpaqueID]seam.ChildResultPublication{}, earlier: map[seam.OpaqueID]struct{}{}}
	st.progress["settled"] = childPublicationProgress{Phase: "settled"}
	st.progress["prepared"] = childPublicationProgress{Phase: "prepared"}
	st.progress["queued"] = childPublicationProgress{Phase: "queued"}
	st.published["queued"] = seam.ChildResultPublication{ResultID: "queued"}
	st.published["receipt-only"] = seam.ChildResultPublication{ResultID: "receipt-only"}
	st.earlier["earlier"] = struct{}{}
	st.progress["earlier"] = childPublicationProgress{Phase: "activating"}
	for id, want := range map[seam.OpaqueID]bool{"settled": true, "prepared": false, "queued": false, "receipt-only": true, "earlier": true, "never-published": false} {
		if got := childPublicationSettled(st, id); got != want {
			t.Errorf("%s: settled=%v, want %v", id, got, want)
		}
	}
}
