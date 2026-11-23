package dag

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Block is the agent waiting for the operator: a Jobs worker started under a blocked goal is
// attributed to it and not held.
func TestBlockedGoalDoesNotHoldItsJobsWorkers(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	attempt := f.admit("a")
	f.control(seam.GoalBlockAction, "block", &seam.GoalBlocker{Kind: "operator_decision", Cause: "waiting for the operator"})
	reply, err := f.capture("a", attempt)
	if err != nil || !reply.Selected {
		t.Fatalf("a blocked goal held its worker: selected=%v err=%v", reply.Selected, err)
	}
}

// Pause holds the work with a goal code and plain words; Resume starts every held task in one call,
// and the Resume does not wait on a run whose tasks only wait for it.
func TestPausedGoalHoldsAndResumeReleasesEveryHeldTask(t *testing.T) {
	ids := []seam.OpaqueID{"a", "b", "c"}
	f := newGoalHoldFixture(t, ids...)
	first := map[seam.OpaqueID]seam.DAGAttemptSnapshot{}
	for _, id := range ids {
		first[id] = f.admit(id)
	}
	paused := f.control(seam.GoalPause, "pause", nil)
	if paused.State != seam.GoalPaused {
		t.Fatalf("pause: %+v", paused)
	}
	for _, id := range ids {
		_, refusal := f.capture(id, first[id])
		f.hold(id, first[id], refusal)
		state, reason, count, _ := f.task(id)
		if state != "held" || reason != "ERR-GOAL-NOT-ACTIVE: goal_not_active" || count != 1 {
			t.Fatalf("held task %s: %s %q %d", id, state, reason, count)
		}
	}
	typed := seam.GoalNotActiveHold("goal", seam.GoalPaused)
	if typed.Code == seam.CodePolicyUnavailable || !strings.Contains(typed.Message, "Waiting for the goal to be resumed") {
		t.Fatalf("hold is not a goal-state hold in plain words: %s %q", typed.Code, typed.Message)
	}
	if n, err := f.s.ReleaseGoalHeld(f.ctx, f.run.RunID); err != nil || n != 0 {
		t.Fatalf("release while paused: %d %v", n, err)
	}
	if runs, err := f.s.ReadGoalDAGRuns(f.ctx, seam.GoalDAGRunQuery{GoalID: f.goal.GoalID, StandingAgentID: f.parent.StandingAgentID}); err != nil || len(runs) != 0 {
		t.Fatalf("a run whose tasks all wait for the goal counted as running work: %d %v", len(runs), err)
	}
	f.control(seam.GoalResume, "resume", nil)
	f.logs.Reset()
	n, err := f.s.ReleaseGoalHeld(f.ctx, f.run.RunID)
	if err != nil || n != len(ids) {
		t.Fatalf("release after resume: %d %v\n%s", n, err, f.logs.String())
	}
	for _, id := range ids {
		state, _, count, current := f.task(id)
		if state != "pending" || count != 2 || current == first[id].AttemptID {
			t.Fatalf("resumed goal's task %s did not start: %s attempts %d current %s", id, state, count, current)
		}
	}
	if line := f.logs.String(); strings.Count(line, "DAG task started again: its goal is active") != len(ids) || !strings.Contains(line, "DAG goal released its held tasks") {
		t.Fatalf("release lines:\n%s", line)
	}
}

// A task held while its goal was blocked (written by an earlier build) starts once the goal is not
// holding work, with no Resume needed.
func TestTaskHeldByAnEarlierBlockStartsWithoutAResume(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	attempt := f.admit("a")
	f.control(seam.GoalPause, "pause", nil)
	_, refusal := f.capture("a", attempt)
	f.hold("a", attempt, refusal)
	f.control(seam.GoalResume, "resume", nil)
	f.control(seam.GoalBlockAction, "block", &seam.GoalBlocker{Kind: "operator_decision", Cause: "waiting"})
	if n, err := f.s.ReleaseGoalHeld(f.ctx, f.run.RunID); err != nil || n != 1 {
		t.Fatalf("release under a blocked goal: %d %v", n, err)
	}
}

// A task whose attempt ended held is retryable: the retry replaces it, and its cancel cancels it.
func TestHeldTaskIsRetryableAndCancellable(t *testing.T) {
	f := newGoalHoldFixture(t, "a")
	attempt := f.admit("a")
	f.control(seam.GoalPause, "pause", nil)
	_, refusal := f.capture("a", attempt)
	f.hold("a", attempt, refusal)
	// The child's job is held once its turn ended held (child_job_settlement.go); the fixture ran no turn.
	jobs, err := f.s.jobs()
	if err != nil {
		t.Fatal(err)
	}
	child, err := jobs.Read(string(attempt.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	held := child
	held.State = jobfiles.StateHeld
	if ok, err := jobs.ReplaceActiveIfUnchanged(f.ctx, child, held); err != nil || !ok {
		t.Fatalf("hold the child job: %v %v", ok, err)
	}
	run, err := f.s.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	g := retryGrant{allowed: true}
	if err = f.s.qualifyPlainRetry(f.ctx, run, seam.DAGTaskCommand{RunID: f.run.RunID, TaskID: "a", CommandID: "retry"}, attempt.WorkOriginID, &g); err != nil || g.direct != directHeldReplaced {
		t.Fatalf("retry of a held task: direct=%q err=%v", g.direct, err)
	}
	if settled, err := cancelHeldTask(run, run.task("a"), run.currentAttempt(run.task("a"))); !settled || err != nil || run.task("a").State != "cancelled" {
		t.Fatalf("cancel of a held task: settled=%v err=%v state=%s", settled, err, run.task("a").State)
	}
}
