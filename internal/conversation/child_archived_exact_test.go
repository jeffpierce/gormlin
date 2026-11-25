package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedChildExactReviewBeyondCappedList(t *testing.T) {
	ctx := context.Background()
	s, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("owner", "parent-op", "placeholder")})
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
	rec.Admission.Producer.ConversationID, rec.Admission.Source = parent.ConversationID, parent
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "old-result", ReceiptID: "old-receipt", ChildWorkOriginID: origin, Producer: rec.Admission.Producer, Parent: parent, Child: rec.Admission.Child, Outcome: seam.OutcomeCompleted}
	pub := seam.ChildResultPublication{ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: seam.WakeAdmission{WorkOriginID: "old-wake", Producer: obs.Producer, Source: parent, Destination: parent, ParentWorkOriginID: &origin}}
	rec.Results, rec.Publications = []seam.ChildResultObservation{obs}, []seam.ChildResultPublication{pub}
	job.Body, _ = json.Marshal(rec)
	job.Owner.ConversationID, job.State = string(parent.ConversationID), jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 501; i++ {
		id := fmt.Sprintf("newer-%03d", i)
		newer := jobfiles.Job{ID: id, Kind: "goal", State: jobfiles.StateDone, CreatedAt: time.Date(2027, 1, 1, 0, 0, i, 0, time.UTC)}
		if err = h.Files.WriteJSON(jobfiles.KindArchiveFolder(childJobKind)+"/"+id+".json", newer); err != nil {
			t.Fatal(err)
		}
	}
	service := joblifecycle.New(h.Jobs, nil)
	if err = service.Register(childJobKind, s); err != nil {
		t.Fatal(err)
	}
	page, err := service.ListArchived()
	if err != nil || page.Total != 502 || len(page.Jobs) != joblifecycle.MaxArchivedShown {
		t.Fatalf("fixture archive page: count=%d total=%d err=%v", len(page.Jobs), page.Total, err)
	}
	for _, row := range page.Jobs {
		if row.ID == job.ID {
			t.Fatal("old fixture unexpectedly appeared in capped list")
		}
	}
	before, archived, err := h.Jobs.ReadRetained(job.ID)
	if err != nil || !archived {
		t.Fatalf("missing archived baseline: %v", err)
	}
	got, err := service.ReadArchivedChildReview(ctx, "owner", job.ID)
	// The publication receipt is read as the delivery it records: no review.
	if err != nil || got.Job.ID != job.ID || got.Job.DeliveryReview != "" || got.Job.OwnerConversationID != string(parent.ConversationID) {
		t.Fatalf("exact archived review: %+v %v", got, err)
	}
	_, foreignErr := service.ReadArchivedChildReview(ctx, "other", job.ID)
	if foreignErr == nil {
		t.Fatal("foreign principal read archived child")
	}
	_, missingErr := service.ReadArchivedChildReview(ctx, "owner", "no-such-child")
	if missingErr == nil || foreignErr.Error() != missingErr.Error() {
		t.Fatal("foreign and absent children produced distinguishable errors")
	}
	if _, err = service.ReadArchivedChildReview(ctx, "", job.ID); err == nil {
		t.Fatal("missing principal read archived child")
	}
	after, archived, err := h.Jobs.ReadRetained(job.ID)
	if err != nil || !archived || string(after.Body) != string(before.Body) {
		t.Fatalf("review changed archive: archived=%v err=%v", archived, err)
	}
}
