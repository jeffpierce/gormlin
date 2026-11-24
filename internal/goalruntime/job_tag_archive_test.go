package goalruntime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTaggedJobArchivedBeforeLink(t *testing.T) {
	r, _, h, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	target := seam.JobTarget{JobID: "tag-job", JobAttemptID: "tag-attempt"}
	ended := seam.JobRecord{JobTarget: target, State: seam.JobTerminal, Outcome: seam.JobSucceeded}
	body, err := json.Marshal(map[string]seam.JobRecord{"record": ended})
	if err != nil {
		t.Fatal(err)
	}
	const title = "echo archived"
	if err := h.Jobs.Write(jobfiles.Job{ID: string(target.JobID), Kind: "command", State: jobfiles.StateDone, Title: title, Body: body}); err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.Archive(string(target.JobID)); err != nil {
		t.Fatal(err)
	}

	var observed seam.JobRecord
	r.SetCommandJobTagging(func(record seam.JobRecord) { observed = record })
	tag := seam.GoalJobTag{GoalID: goal.GoalID, JobID: target.JobID, OperationID: "tag", StandingAgentID: coord.StandingAgentID}
	// The first tag lookup returned this running snapshot before settlement and archive.
	_, err = r.tagCommandJob(ctx, tag, seam.JobRecord{JobTarget: target, State: seam.JobRunning}, seam.GoalJobTagReceipt{})
	if err != nil {
		t.Fatal(err)
	}
	if observed.JobTarget != target || observed.Outcome != ended.Outcome {
		t.Errorf("ended observer got %v, want %v", observed.JobTarget, target)
	}
	children, _, err := r.store.ChildJobRuns(ctx, goal.GoalID, seam.MaxGoalRuns)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		if child.RunID == target.JobID {
			if child.Title != title {
				t.Errorf("archived title = %q, want %q", child.Title, title)
			}
			return
		}
	}
	t.Fatal("missing tagged child")
}
