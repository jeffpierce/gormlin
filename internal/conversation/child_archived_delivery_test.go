package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedChildDeliveryReviewUsesRetainedAssignment(t *testing.T) {
	ctx := context.Background()
	// The wake and inbox book is package-global and other tests leave entries in it, so the check below that the
	// archive read created none counts in a book of this test's own, empty from the start.
	oldFlight := processFlight
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	t.Cleanup(func() { processFlight = oldFlight })
	s, homes := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("p", "parent-op", "placeholder")})
	parent, err := createRootWithTitleSource(ctx, "parent-agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	origin := rosterFixtureID(t, 0)
	job, err := homes.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Admission.Producer.ConversationID, rec.Admission.Source = parent.ConversationID, parent
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "archived-result", ReceiptID: "archived-receipt", ChildWorkOriginID: origin, Producer: rec.Admission.Producer, Parent: parent, Child: rec.Admission.Child, Outcome: seam.OutcomeCompleted}
	pub := seam.ChildResultPublication{ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: seam.WakeAdmission{WorkOriginID: "archived-wake", Producer: obs.Producer, Source: parent, Destination: parent, ParentWorkOriginID: &origin}}
	rec.Results, rec.Publications = []seam.ChildResultObservation{obs}, []seam.ChildResultPublication{pub}
	job.Body, _ = json.Marshal(rec)
	job.State, job.Cause = jobfiles.StateDone, "original completion cause"
	job.Owner.ConversationID = string(parent.ConversationID)
	if err = homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = homes.Jobs.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	before, archived, err := homes.Jobs.ReadRetained(job.ID)
	if err != nil || !archived {
		t.Fatalf("archive baseline: archived=%v %v", archived, err)
	}
	service := joblifecycle.New(homes.Jobs, nil)
	if err = service.Register(childJobKind, s); err != nil {
		t.Fatal(err)
	}
	page, err := service.ListArchived()
	if err != nil || len(page.Jobs) != 1 {
		t.Fatalf("archive read: %+v %v", page, err)
	}
	// The publication receipt is read as the delivery it records: no review.
	row := page.Jobs[0]
	if row.Cause != job.Cause || row.OwnerConversationID != string(parent.ConversationID) || row.DeliveryReview != "" {
		t.Fatalf("archived row: %+v", row)
	}
	encoded, _ := json.Marshal(page)
	if strings.Contains(string(encoded), `"delivery_review"`) {
		t.Fatalf("tool/bridge archive JSON carries a review of a delivered result: %s", encoded)
	}
	stored, archived, err := homes.Jobs.ReadRetained(job.ID)
	if err != nil || !archived || string(stored.Body) != string(before.Body) {
		t.Fatalf("review changed retained evidence: archived=%v %v", archived, err)
	}
	f := s.flight()
	f.mu.Lock()
	wakes, inbox := len(f.wakes), len(f.inbox)
	f.mu.Unlock()
	if wakes != 0 || inbox != 0 {
		t.Fatal("archive read created a wake or inbox item")
	}
	bad := job
	bad.Body = []byte(`{"admission":`)
	if _, err = s.ArchivedJobDeliveryReview(ctx, bad); err == nil {
		t.Fatal("unreadable retained assignment was accepted")
	}
}

// A result's last publication progress row decides whether it awaits delivery:
// a prepared row followed by a queued row for the same result is not pending,
// while a result whose last row is prepared is.
func TestArchivedChildReviewReadsTheLastProgressRowPerResult(t *testing.T) {
	s := NewStore(nil, nil)
	origin := seam.NewOpaqueID()
	obs := func(id seam.OpaqueID) seam.ChildResultObservation {
		return seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: id, ReceiptID: id + "-receipt", ChildWorkOriginID: origin, Outcome: seam.OutcomeCompleted}
	}
	row := func(id seam.OpaqueID, phase string) childPublicationProgress {
		return childPublicationProgress{Phase: phase, Publication: seam.ChildResultPublication{ResultID: id}}
	}
	review := func(rows ...childPublicationProgress) string {
		rec := childOriginRecord{Results: []seam.ChildResultObservation{obs("a"), obs("b")}, PublicationProgress: rows}
		body, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.ArchivedJobDeliveryReview(context.Background(), jobfiles.Job{ID: string(origin), Kind: childJobKind, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := review(row("a", "prepared"), row("a", "queued"), row("b", "queued")); got != "" {
		t.Fatalf("a prepared row followed by a queued row for the same result was reviewed as pending: %q", got)
	}
	if got := review(row("a", "queued"), row("b", "queued"), row("a", "prepared")); !strings.Contains(got, "awaiting delivery") {
		t.Fatalf("a result whose last row is prepared was not reviewed as pending: %q", got)
	}
}
