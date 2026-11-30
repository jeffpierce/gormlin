package dag

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An owner write may have reached disk while the in-memory run still holds
// nil. Recovery must not overwrite that evidence or another attempt in the
// same run; other runs must remain independently recoverable.
func TestRecoverAdmissionsKeepsUnknownAndContinues(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	transcripts := filepath.Join(root, "transcripts")
	files, err := conversation.NewTranscriptFiles(transcripts)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err = files.AppendFact(ctx, "parent", "root", conversation.ConversationRoot{StandingAgentID: "agent", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = files.AppendFact(ctx, "parent", "head", conversation.Head{ConversationID: "parent", HeadID: "head", CommittedAt: now}); err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(transcripts); err != nil {
		t.Fatal(err)
	}
	pending := seam.ChildCreateCommand{CommandID: "child-command", ProducerRevision: 1}
	other := seam.ChildCreateCommand{CommandID: "other-command", ProducerRevision: 1}
	run := &runDoc{RunID: "run", Principal: "principal", Parent: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "head"}, State: "running", CreatedAt: now.Format(time.RFC3339Nano),
		Tasks: []*taskDoc{{ID: "task-one", Current: "attempt-one", Attempts: []*attemptDoc{{ID: "attempt-one", State: "pending", Reason: "admission_incomplete", AdmissionPending: &pending}}},
			{ID: "task-two", Current: "attempt-two", Attempts: []*attemptDoc{{ID: "attempt-two", State: "pending", AdmissionPending: &other, Admission: &seam.ChildAdmission{WorkOriginID: "other-origin"}}}}}}
	s := &Store{homes: h, conversations: c, lifetime: ctx, log: slog.Default()}
	// The owner write landed on disk but its acknowledgment was lost: retain
	// the old nil snapshot in the registry, as mutate does on persistence error.
	disk, err := cloneRun(run)
	if err != nil {
		t.Fatal(err)
	}
	disk.Tasks[0].Attempts[0].Admission = &seam.ChildAdmission{WorkOriginID: "retained-origin", ReceiptID: "retained-receipt"}
	disk.Tasks[0].Attempts[0].WorkOriginID = "retained-origin"
	if err = s.persist(disk); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	if err = s.RecoverAdmissions(ctx, "run"); err == nil {
		t.Fatal("recovery did not hold the run with an unknown admission")
	}
	unrelated := &runDoc{RunID: "unrelated", State: "running"}
	s.reg.runs[unrelated.RunID] = unrelated
	if err = s.RecoverAdmissions(ctx, unrelated.RunID); err != nil {
		t.Fatalf("unknown child blocked unrelated run recovery: %v", err)
	}
	job, err := h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	var saved runDoc
	if err = json.Unmarshal(job.Body, &saved); err != nil {
		t.Fatal(err)
	}
	first := saved.Tasks[0].Attempts[0]
	if first.Admission == nil || first.Admission.ReceiptID != "retained-receipt" || first.AdmissionPending == nil || first.AdmissionAborted {
		t.Fatalf("uncertain original was overwritten: %+v", first)
	}
	if current := run.Tasks[0].Attempts[0]; current.AdmissionPending == nil || current.AdmissionAborted {
		t.Fatalf("unconfirmed in-memory attempt was settled: %+v", current)
	}
}
