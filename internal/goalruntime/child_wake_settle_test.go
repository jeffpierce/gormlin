package goalruntime

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func recoverChildWakes(t *testing.T, r *Runtime, c commandBoundaryStore, passes int) error {
	t.Helper()
	var err error
	for i := 0; i < passes; i++ {
		err = r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute)
	}
	return err
}

func wantSettledChildWake(t *testing.T, r *Runtime) {
	t.Helper()
	if left, err := r.store.PendingChildJobWakes(context.Background()); err != nil || len(left) != 0 {
		t.Fatalf("the wake is still listed: %+v %v", left, err)
	}
}

func countDefaultLog(t *testing.T) *messageCounter {
	counter, previous := &messageCounter{n: map[string]int{}}, slog.Default()
	slog.SetDefault(slog.New(counter))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return counter
}

// A goal stopped or completed after its job ended gets no wake; the wake is settled and logged once.
func TestEndedGoalGetsNoChildWake(t *testing.T) {
	for _, phase := range []string{"pending", "started", "prepared"} {
		for _, action := range []seam.GoalAction{seam.GoalStop, seam.GoalComplete} {
			t.Run(phase+" "+string(action), func(t *testing.T) {
				r, c, h, goal, job, coord := childWakeRetryFixture(t)
				prepareChildWake(t, r, c, goal, job.JobTarget, coord, phase)
				controlChildWakeGoal(t, r, goal.GoalID, action)
				counter := countDefaultLog(t)
				r = restartChildWake(t, h, goals.PreviousExit{Known: true, Clean: true})
				if err := recoverChildWakes(t, r, c, 3); err != nil {
					t.Fatal(err)
				}
				wantSettledChildWake(t, r)
				if n := pendingWakes(t, c, coord); n != 0 {
					t.Fatalf("an ended goal got %d wakes", n)
				}
				if n := counter.take("goal child wake settled"); n != 1 {
					t.Fatalf("settled logged %d times in 3 passes, want 1", n)
				}
			})
		}
	}
}

// A goal paused after its job ended gets no wake while paused; Resume continues it once and the wake is then settled.
func TestPausedGoalGetsNoChildWakeUntilResume(t *testing.T) {
	for _, phase := range []string{"started", "prepared"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			r, c, h, goal, job, coord := childWakeRetryFixture(t)
			prepareChildWake(t, r, c, goal, job.JobTarget, coord, phase)
			controlChildWakeGoal(t, r, goal.GoalID, seam.GoalPause)
			r = restartChildWake(t, h, goals.PreviousExit{Known: true, Clean: true})
			if err := recoverChildWakes(t, r, c, 2); err == nil || !strings.Contains(err.Error(), "the goal is paused") {
				t.Fatalf("paused goal's wake: %v", err)
			}
			if n := pendingWakes(t, c, coord); n != 0 {
				t.Fatalf("a paused goal got %d wakes", n)
			}
			r.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
				return r.ResumeKickoff(ctx, ctx, c, receipt, caller, syntheticChildRoute)
			})
			if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: goal.GoalID},
				seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", SourceConversationID: coord.ConversationID, DirectHumanRequest: true}); err != nil {
				t.Fatal(err)
			}
			if err := recoverChildWakes(t, r, c, 2); err != nil {
				t.Fatalf("after Resume: %v", err)
			}
			if n := pendingWakes(t, c, coord); n != 1 {
				t.Fatalf("Resume left %d wakes, want 1", n)
			}
		})
	}
}

// Another turn ran after the job ended, before any wake was decided: that turn saw the end, so the wake is settled,
// also when the turn left the goal waiting on other work.
func TestChildWakeOvertakenByAnotherTurnIsSettled(t *testing.T) {
	for name, observation := range map[string]seam.GoalContinuationObservation{
		"parked for the operator": {OperatorStop: true},
		"parked on other work":    {OutstandingChildWork: []seam.OpaqueID{"other"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, c, h, goal, job, coord := childWakeRetryFixture(t)
			prepareChildWake(t, r, c, goal, job.JobTarget, coord, "started")
			reportChildWakeProgress(t, r, goal)
			observation.GoalID, observation.BoundaryOperationID = goal.GoalID, "later-turn"
			if _, err := r.store.EvaluateGoalBoundary(context.Background(), observation); err != nil {
				t.Fatal(err)
			}
			if err := r.store.StartChildJobWake(context.Background(), goal.GoalID, job.JobTarget); err == nil {
				t.Fatal("an overtaken wake was started again")
			}
			r = restartChildWake(t, h, goals.PreviousExit{Known: true, Clean: true})
			if err := recoverChildWakes(t, r, c, 2); err != nil {
				t.Fatal(err)
			}
			wantSettledChildWake(t, r)
			if n := pendingWakes(t, c, coord); n != 0 {
				t.Fatalf("the job's end was delivered again: %d wakes", n)
			}
		})
	}
}

// The wake was taken by a turn before its own record said finished: it is settled, not held or delivered again.
func TestAdmittedChildWakeIsSettled(t *testing.T) {
	ctx := context.Background()
	r, c, _, goal, job, coord := childWakeRetryFixture(t)
	d := prepareChildWake(t, r, c, goal, job.JobTarget, coord, "prepared")
	if err := r.store.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goal.GoalID, DecisionID: d.DecisionID, InboxItemID: "item"}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.RecordGoalContinuationAdmission(ctx, seam.GoalContinuationAdmission{GoalID: goal.GoalID, DecisionID: d.DecisionID,
		InboxItemID: "item", OperationID: "parent", ReceiptID: "receipt", GoalRevision: goal.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := recoverChildWakes(t, r, c, 2); err != nil {
		t.Fatal(err)
	}
	wantSettledChildWake(t, r)
	if n := pendingWakes(t, c, coord); n != 0 {
		t.Fatalf("an admitted wake was delivered again: %d", n)
	}
}

// Recovery is decided by the exact child, attempt and decision, never by the goal alone.
func TestChildWakeRecoveryKeepsExactIdentity(t *testing.T) {
	ctx := context.Background()
	r, c, _, goal, job, coord := childWakeRetryFixture(t)
	d := prepareChildWake(t, r, c, goal, job.JobTarget, coord, "prepared")
	reportChildWakeProgress(t, r, goal)
	found, err := r.store.PendingChildJobWakes(ctx)
	if err != nil || len(found) != 1 {
		t.Fatalf("candidate: %+v %v", found, err)
	}
	other := found[0]
	other.Job.JobAttemptID = "another"
	if err := r.store.RestoreChildJobWakeBinding(ctx, other, d.DecisionID, "item", d.ContinuationCommand); err == nil {
		t.Fatal("another attempt took the wake")
	}
	if err := r.store.RestoreChildJobWakeBinding(ctx, found[0], "another", "item", d.ContinuationCommand); err == nil {
		t.Fatal("another decision took the wake")
	}
	if _, err := r.store.SettleChildJobWake(ctx, goal.GoalID, other.Job); err == nil {
		t.Fatal("another attempt settled the wake")
	}
	if err := r.store.RestoreChildJobWakeBinding(ctx, found[0], d.DecisionID, "item", d.ContinuationCommand); err != nil {
		t.Fatalf("exact wake after progress: %v", err)
	}
}

// Stop cancels the goal's running job before it saves Stopped. The job's end then decides nothing, and must not
// leave a record that makes every other goal's wakes unreadable.
func TestStopOfAGoalWaitingOnItsJobLeavesWakesReadable(t *testing.T) {
	r, c, _, goal, job, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	r.SetChildJobCanceller(func(context.Context, seam.OpaqueID, seam.JobTarget, string) error {
		ended := job
		ended.Outcome, ended.UpdatedAt = seam.JobCancelled, time.Now()
		return r.ObserveChildJobTerminal(ctx, ctx, c, ended, syntheticChildRoute)
	})
	if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop", Action: seam.GoalStop, GoalID: goal.GoalID},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}); err != nil {
		t.Fatal(err)
	}
	if err := recoverChildWakes(t, r, c, 1); err != nil {
		t.Fatalf("recovery after Stop: %v", err)
	}
	if n := pendingWakes(t, c, coord); n != 0 {
		t.Fatalf("a stopped goal got %d wakes", n)
	}
}
