package goalruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreRaceStore runs before between a Resume's inspection of a saved wake and its restore.
type restoreRaceStore struct {
	*conversation.Store
	before func()
}

func (s *restoreRaceStore) RestoreGoalWake(ctx context.Context, target seam.GoalTarget, goal, command seam.OpaqueID, hook conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	if before := s.before; before != nil {
		s.before = nil
		before()
	}
	return s.Store.RestoreGoalWake(ctx, target, goal, command, hook)
}

func noChildRoute(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
	return seam.RouteModelCoordinate{}, 0, errors.New("no model can be selected")
}

// resumeChildWakeGoal is the operator's Resume, with the host's kickoff over store.
func resumeChildWakeGoal(r *Runtime, store resumeKickoffStore, goal seam.OpaqueID, chat seam.ConversationCoordinate, route GoalContinuationSelection) error {
	r.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
		return r.ResumeKickoff(ctx, ctx, store, receipt, caller, route)
	})
	_, err := r.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: goal},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", SourceConversationID: chat.ConversationID, DirectHumanRequest: true})
	return err
}

// heldChildWakeFixture is a goal whose job ended while no model could be selected: the goal is blocked, its wake held.
func heldChildWakeFixture(t *testing.T) (*Runtime, *conversation.Store, *homes.Homes, seam.GoalReceipt, seam.JobRecord, seam.ConversationCoordinate) {
	t.Helper()
	r, c, h, goal, job, chat := childWakeRetryFixture(t)
	if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, job, noChildRoute); err == nil {
		t.Fatal("the wake started without a model")
	}
	return r, c, h, goal, job, chat
}

func wantOneChildWake(t *testing.T, r *Runtime, c *conversation.Store, goal seam.OpaqueID, chat seam.ConversationCoordinate) {
	t.Helper()
	if n := pendingWakes(t, c, chat); n != 1 {
		t.Fatalf("the agent has %d wakes, want 1", n)
	}
	page, err := r.ReadGoal(context.Background(), seam.GoalReadQuery{GoalID: goal, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].State != seam.GoalActive {
		t.Fatalf("goal: %+v %v", page, err)
	}
}

// The watcher and the operator's Resume run freely as in the app: saving the Resume is the goal write that starts
// the watcher's pass. One Resume queues one wake, every time.
func TestResumeBesideTheChildWakeWatcherQueuesOneWake(t *testing.T) {
	const runs = 40
	for _, phase := range []string{"blocked", "prepared"} {
		counts := map[int]int{}
		for i := 0; i < runs; i++ {
			var r *Runtime
			var c *conversation.Store
			var goal seam.GoalReceipt
			var chat seam.ConversationCoordinate
			if phase == "blocked" {
				r, c, _, goal, _, chat = heldChildWakeFixture(t)
			} else {
				var job seam.JobRecord
				r, c, _, goal, job, chat = childWakeRetryFixture(t)
				prepareChildWake(t, r, c, goal, job.JobTarget, chat, phase)
				controlChildWakeGoal(t, r, goal.GoalID, seam.GoalPause)
			}
			writes, stop, done := r.store.Subscribe(), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				for {
					select {
					case <-stop:
						return
					case <-writes.C():
						_ = r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute)
					}
				}
			}()
			err := resumeChildWakeGoal(r, c, goal.GoalID, chat, syntheticChildRoute)
			close(stop)
			<-done
			writes.Close()
			if err != nil {
				t.Fatalf("%s, run %d: Resume: %v", phase, i, err)
			}
			if err := recoverChildWakes(t, r, c, 2); err != nil {
				t.Fatalf("%s, run %d: recovery after Resume: %v", phase, i, err)
			}
			counts[pendingWakes(t, c, chat)]++
		}
		if counts[1] != runs {
			t.Errorf("%s: runs by wakes queued %v, want one wake in all %d", phase, counts, runs)
		}
	}
}

// Between a Resume's look at the saved wake and its restore, the recovery comes to the same wake.
func TestResumeAndRecoveryRestoreOneWake(t *testing.T) {
	for _, late := range []bool{true, false} {
		name := "the recovery had checked the goal before the Resume"
		if late {
			name = "the recovery's pass starts now"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			r, c, _, goal, job, chat := childWakeRetryFixture(t)
			d := prepareChildWake(t, r, c, goal, job.JobTarget, chat, "prepared")
			controlChildWakeGoal(t, r, goal.GoalID, seam.GoalPause)
			ran := false
			race := &restoreRaceStore{Store: c, before: func() {
				ran = true
				if late {
					if err := recoverChildWakes(t, r, c, 1); err == nil || !strings.Contains(err.Error(), "a Resume of this goal has not decided") {
						t.Errorf("the recovery beside the Resume: %v", err)
					}
					return
				}
				if _, err := c.RestoreGoalWake(ctx, d.Target, goal.GoalID, d.ContinuationCommand, func(ctx context.Context, wake seam.WakeAdmission) error {
					return r.store.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goal.GoalID, DecisionID: d.DecisionID, InboxItemID: wake.WorkOriginID})
				}); err != nil {
					t.Errorf("the recovery's restore: %v", err)
				}
			}}
			if err := resumeChildWakeGoal(r, race, goal.GoalID, chat, syntheticChildRoute); err != nil || !ran {
				t.Fatalf("Resume: %v (raced: %v)", err, ran)
			}
			if err := recoverChildWakes(t, r, c, 2); err != nil {
				t.Fatal(err)
			}
			wantOneChildWake(t, r, c, goal.GoalID, chat)
		})
	}
}

// Another decision lands between the start of a job's wake and the job's own decision: the job gets none, its wake
// is settled, and the wakes of other goals are still read.
func TestRefusedChildWakeDecisionSettlesTheWake(t *testing.T) {
	for _, owner := range []string{"job observer", "recovery"} {
		t.Run(owner, func(t *testing.T) {
			ctx := context.Background()
			r, c, h, goal, job, chat := childWakeRetryFixture(t)
			other := addGoalWithEndedJob(t, r, c, h)
			race := &boundaryRaceStore{Store: c, before: func() {
				if _, err := r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "turn", OperatorStop: true}); err != nil {
					t.Error(err)
				}
			}}
			var err error
			if owner == "job observer" {
				err = r.ObserveChildJobTerminal(ctx, ctx, race, job, syntheticChildRoute)
			} else {
				prepareChildWake(t, r, c, goal, job.JobTarget, chat, "started")
				for _, wake := range mustPendingChildWakes(t, r) {
					if wake.GoalID == goal.GoalID {
						err = r.recoverChildJobWake(ctx, ctx, race, wake, syntheticChildRoute)
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if left := mustPendingChildWakes(t, r); len(left) != 1 || left[0].GoalID != other {
				t.Fatalf("listed after the refusal: %+v, want only goal %s", left, other)
			}
			if n := pendingWakes(t, c, chat); n != 0 {
				t.Fatalf("a job overtaken by a turn queued %d wakes", n)
			}
			if err := r.store.StartChildJobWake(ctx, goal.GoalID, job.JobTarget); err == nil || !strings.Contains(err.Error(), "not_required") {
				t.Fatalf("the refused wake: %v, want not_required", err)
			}
		})
	}
}

// While a Resume has not decided, the job's wake leaves the goal to it.
func TestChildWakeLeavesAResumingGoalAlone(t *testing.T) {
	ctx := context.Background()
	r, c, _, goal, _, chat := heldChildWakeFixture(t)
	var held error
	race := &boundaryRaceStore{Store: c, before: func() { held = recoverChildWakes(t, r, c, 1) }}
	if err := resumeChildWakeGoal(r, race, goal.GoalID, chat, syntheticChildRoute); err != nil {
		t.Fatal(err)
	}
	if held == nil || !strings.Contains(held.Error(), "a Resume of this goal has not decided") {
		t.Fatalf("the recovery beside the Resume: %v", held)
	}
	if d, err := r.store.ResumeBoundaryDecision(ctx, goal.GoalID, "resume"); err != nil || d == nil || d.Outcome != seam.GoalBoundaryContinueReady {
		t.Fatalf("the Resume did not decide itself: %+v %v", d, err)
	}
	if err := recoverChildWakes(t, r, c, 2); err != nil {
		t.Fatal(err)
	}
	wantOneChildWake(t, r, c, goal.GoalID, chat)
	wantSettledChildWake(t, r)
}

// A Resume that ended without a decision does not hold the job's wake: not when its kickoff failed beside a progress
// report, and not when the process ended. One saved before the host was ready holds it until the host handled it.
func TestChildWakeIsDeliveredAfterAResumeThatDecidedNothing(t *testing.T) {
	ctx := context.Background()
	t.Run("kickoff failed", func(t *testing.T) {
		r, c, _, goal, _, chat := heldChildWakeFixture(t)
		writes := r.store.Subscribe()
		defer writes.Close()
		err := resumeChildWakeGoal(r, c, goal.GoalID, chat, func(ctx context.Context, target seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
			reportChildWakeProgress(t, r, goal)
			for len(writes.C()) > 0 {
				<-writes.C()
			}
			return noChildRoute(ctx, target)
		})
		if err == nil {
			t.Fatal("the Resume started without a model")
		}
		if len(writes.C()) == 0 {
			t.Fatal("nothing tells the watcher that the Resume ended")
		}
		if err := recoverChildWakes(t, r, c, 2); err != nil {
			t.Fatal(err)
		}
		wantOneChildWake(t, r, c, goal.GoalID, chat)
	})
	t.Run("process ended", func(t *testing.T) {
		r, c, h, goal, _, chat := heldChildWakeFixture(t)
		controlChildWakeGoal(t, r, goal.GoalID, seam.GoalResume)
		r = restartChildWake(t, h, goals.PreviousExit{Known: true, Clean: true})
		if err := recoverChildWakes(t, r, c, 2); err != nil {
			t.Fatal(err)
		}
		wantOneChildWake(t, r, c, goal.GoalID, chat)
	})
	t.Run("saved before the host was ready", func(t *testing.T) {
		r, c, h, goal, _, chat := heldChildWakeFixture(t)
		if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "early", Action: seam.GoalResume, GoalID: goal.GoalID},
			seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", SourceConversationID: chat.ConversationID, DirectHumanRequest: true, StartupResume: true}); err != nil {
			t.Fatal(err)
		}
		r = restartChildWake(t, h, goals.PreviousExit{Known: true, Clean: true})
		r.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
			return r.ResumeKickoff(ctx, ctx, c, receipt, caller, syntheticChildRoute)
		})
		if err := recoverChildWakes(t, r, c, 1); err == nil {
			t.Fatal("the wake did not leave the goal to the saved Resume")
		}
		if _, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil {
			t.Fatal(err)
		}
		if err := recoverChildWakes(t, r, c, 2); err != nil {
			t.Fatal(err)
		}
		wantOneChildWake(t, r, c, goal.GoalID, chat)
	})
}
