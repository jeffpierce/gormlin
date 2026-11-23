package goals

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalDeletionChecksPendingWork(t *testing.T) {
	now := time.Now().UTC()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// A goal's history is in its sidecar, which the guard reads through the process's goal store.
	store := NewStore(h, nil, nil)
	g := &goal{job: jobfiles.Job{ID: "goal", CreatedAt: now}, body: goalBody{
		PrincipalID: "principal", StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}, State: seam.GoalCompleted,
	}}
	job := func() jobfiles.Job {
		if err := store.save(g); err != nil {
			t.Fatal(err)
		}
		j, err := h.Jobs.Read("goal")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if err := VerifyJobDeletion(context.Background(), job()); err != nil {
		t.Fatalf("settled goal refused: %v", err)
	}
	g.body.Children = []childRecord{{WorkOriginID: "child", State: "outstanding"}}
	if err := VerifyJobDeletion(context.Background(), job()); err == nil {
		t.Fatal("goal with outstanding child was accepted")
	}
	g.body.Children = nil
	g.body.Decisions = []seam.GoalContinuationDecision{{DecisionID: "decision", RecordedAt: now, Admission: &seam.GoalContinuationAdmission{GoalID: "goal", DecisionID: "decision", InboxItemID: "item", OperationID: "operation", ReceiptID: "receipt"}}}
	if err := VerifyJobDeletion(context.Background(), job()); err == nil {
		t.Fatal("unconfirmed continuation was accepted")
	}
	g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{DecisionID: "later", BoundaryOperationID: "operation", RecordedAt: now.Add(time.Second)})
	if err := VerifyJobDeletion(context.Background(), job()); err != nil {
		t.Fatalf("retained completion boundary refused: %v", err)
	}
}

func TestCommandDeletionChecksRetainedGoalOwnership(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := jobfiles.New(files, nil)
	raw, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}}})
	if err != nil {
		t.Fatal(err)
	}
	err = VerifyCommandJobDisposition(context.Background(), store, jobfiles.Job{ID: "job", Kind: "command", Body: raw})
	if err != nil {
		t.Fatalf("unlinked command refused: %v", err)
	}
}
