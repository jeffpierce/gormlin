package goalruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal with more command jobs than its view shows lists the newest
// seam.MaxGoalRuns, titled, and says more exist; it opens only those files.
// On Jeff's install a goal with 151 jobs opened all 151 on every goal read
// (~1 s each, two reads a second from the Board).
func TestGoalViewListsOnlyTheNewestCommandJobs(t *testing.T) {
	r, _, h, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	r.SetCommandJobTagging(func(seam.JobRecord) {})
	const total = seam.MaxGoalRuns + 7
	for i := 0; i < total; i++ {
		target := seam.JobTarget{JobID: seam.OpaqueID(fmt.Sprintf("cap-job-%02d", i)), JobAttemptID: seam.OpaqueID(fmt.Sprintf("cap-attempt-%02d", i))}
		record := seam.JobRecord{JobTarget: target, State: seam.JobTerminal, Outcome: seam.JobSucceeded}
		body, err := json.Marshal(map[string]seam.JobRecord{"record": record})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Jobs.Write(jobfiles.Job{ID: string(target.JobID), Kind: "command", State: jobfiles.StateDone, Title: fmt.Sprintf("job %02d", i), Body: body}); err != nil {
			t.Fatal(err)
		}
		tag := seam.GoalJobTag{GoalID: goal.GoalID, JobID: target.JobID, OperationID: seam.OpaqueID(fmt.Sprintf("tag-%02d", i)), StandingAgentID: coord.StandingAgentID}
		if _, err := r.tagCommandJob(ctx, tag, seam.JobRecord{JobTarget: target, State: seam.JobRunning}, seam.GoalJobTagReceipt{}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, more, err := r.store.ChildJobRuns(ctx, goal.GoalID, seam.MaxGoalRuns)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != seam.MaxGoalRuns || !more {
		t.Fatalf("listed %d jobs more=%v, want %d and more", len(jobs), more, seam.MaxGoalRuns)
	}
	for i := 1; i < len(jobs); i++ {
		if jobs[i].CreatedAt.After(jobs[i-1].CreatedAt) {
			t.Fatalf("not newest first at %d: %v after %v", i, jobs[i].CreatedAt, jobs[i-1].CreatedAt)
		}
	}
	for _, job := range jobs {
		if job.Title == "" {
			t.Fatalf("job %s listed without its title", job.RunID)
		}
	}
	if jobs[0].RunID != seam.OpaqueID(fmt.Sprintf("cap-job-%02d", total-1)) {
		t.Fatalf("newest listed is %s, want the last tagged job", jobs[0].RunID)
	}
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("goal read: %v %+v", err, page)
	}
	if !page.Goals[0].RunsMore || len(page.Goals[0].Runs) > seam.MaxGoalRuns {
		t.Fatalf("goal view runs=%d more=%v, want at most %d and more", len(page.Goals[0].Runs), page.Goals[0].RunsMore, seam.MaxGoalRuns)
	}
}
