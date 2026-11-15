package dag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGDeletionRequiresResolvedOwners(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, conversations: &conversation.Store{}}
	run := runDoc{RunID: "run", State: "completed", Parent: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}}
	job := func() jobfiles.Job {
		raw, err := json.Marshal(run)
		if err != nil {
			t.Fatal(err)
		}
		return jobfiles.Job{ID: "run", Kind: kindDAG, State: jobfiles.StateDone, Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "agent"}, Body: raw}
	}
	if err := s.VerifyJobDeletion(context.Background(), job()); err != nil {
		t.Fatalf("settled empty run refused: %v", err)
	}
	run.GoalID = "goal"
	if err := s.VerifyJobDeletion(context.Background(), job()); err == nil {
		t.Fatal("unverified goal-linked run was accepted")
	}
	run.GoalID = ""
	run.Tasks = []*taskDoc{{ID: "task", Attempts: []*attemptDoc{{ID: "attempt", State: "pending"}}}}
	if err := s.VerifyJobDeletion(context.Background(), job()); err == nil {
		t.Fatal("run with unfinished attempt was accepted")
	}
}
