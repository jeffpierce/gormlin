package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// After a restart the live child state holds active children only; a card
// whose child was archived is still named from the archived record, and one
// whose record was deleted gets the plain label instead of a failure.
func TestChildResultLabelAfterArchiveAndRestart(t *testing.T) {
	ctx := context.Background()
	_, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("owner", "parent-op", "parent-conv")})
	origin := rosterFixtureID(t, 0)
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Command.Title = "Fix the archive labels"
	rec.Results = []seam.ChildResultObservation{{SchemaVersion: seam.ChildResultSchema, ResultID: "archived-result", ReceiptID: "r",
		ChildWorkOriginID: origin, Producer: rec.Admission.Producer, Child: rec.Admission.Child, Parent: rec.Admission.Source, Outcome: seam.OutcomeCompleted}}
	job.Body, _ = json.Marshal(rec)
	job.State = jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	root := h.Files.Root()
	reopenedHomes, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(reopenedHomes, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	label, err := s.ReadChildResultLabel(ctx, seam.ChildResultObservationRequest{ResultID: "archived-result"})
	if err != nil || label.Title != "Fix the archive labels" || label.Agent != "child-agent" {
		t.Fatalf("archived child label: %+v %v", label, err)
	}
	plain, err := s.ReadChildResultLabel(ctx, seam.ChildResultObservationRequest{ResultID: "deleted-result"})
	if err != nil || plain.Title != "" || plain.Agent != childResultPlainAgent || plain.ResultID != "deleted-result" {
		t.Fatalf("deleted child label: %+v %v", plain, err)
	}
}
