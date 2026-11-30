package dag

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Exercise the saved run and the same projection and control used by Jobs and
// Board. The fixture performs no provider work.
func TestExhaustedReviewHoldCanBeRuled(t *testing.T) {
	for _, action := range []seam.DAGTaskAction{seam.DAGActionAcceptAnyway, seam.DAGActionRetryAt, seam.DAGActionCancelTask} {
		t.Run(string(action), func(t *testing.T) {
			ctx := context.Background()
			s, run, reviewed, _ := taskStore("", "a", "b")
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s.homes = h
			endpoint := setupReplayControlFixture(t, s)
			run.Principal = string(endpoint.PrincipalID)
			level := 0
			reviewed.Key, reviewed.Spec.Key, reviewed.State, reviewed.Current = "work", "work", "pending", "work-attempt"
			reviewed.Attempts = []*attemptDoc{{ID: reviewed.Current, State: "completed", Level: &level, ConfigRevision: 1, CreatedAt: now()}}
			reviewed.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt", MinLevel: 1}
			reviewer := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Key: "review", Reviews: "work"}, State: "pending", Current: "review-attempt",
				Attempts: []*attemptDoc{{ID: "review-attempt", State: "completed", ConfigRevision: 1, CreatedAt: now(), Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs better evidence", ReviewedTaskID: reviewed.ID, ReviewedAttemptID: reviewed.Current}}}}
			run.CreatedAt, run.State, run.Tasks = now(), "running", []*taskDoc{reviewed, reviewer}
			if err := s.insert(run); err != nil {
				t.Fatal(err)
			}
			s.holdAfterRefusal(run.RunID, reviewed.ID)
			if err := s.read(run.RunID, func(saved *runDoc) error {
				snapshot, err := s.snapshotRun(ctx, saved)
				if err != nil {
					return err
				}
				hold := snapshot.Tasks[0].ReviewHold
				if hold == nil || hold.Cause != causeNoHigherMember || !strings.Contains(hold.Summary, "no higher-level member") || !strings.Contains(hold.Summary, "needs better evidence") {
					t.Fatalf("missing exhaustion and verdict in projected hold: %+v", hold)
				}
				if len(hold.Actions) != 3 || len(hold.RetryChoices) != 2 {
					t.Fatalf("missing ruling choices: %+v", hold)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "command", RunID: run.RunID, TaskID: reviewed.ID, ExpectedAttemptID: reviewed.Current, Action: action}
			if action == seam.DAGActionRetryAt {
				cmd.RetryChoice = "member:0"
			}
			result, err := s.ControlDAG(ctx, cmd)
			if err != nil {
				t.Fatalf("ruling %s: %v", action, err)
			}
			if result.ReceiptID == "" {
				t.Fatal("ruling did not produce a receipt")
			}
			reopened := &Store{homes: h, log: s.log, pools: s.pools}
			if err := reopened.read(run.RunID, func(saved *runDoc) error {
				work, judge := saved.task(reviewed.ID), saved.task(reviewer.ID)
				if work.Attempts[0].Operator == nil {
					t.Fatal("ruling was not retained")
				}
				switch action {
				case seam.DAGActionAcceptAnyway:
					if work.State != "completed" || judge.State != "completed" {
						t.Fatalf("accepted states %s / %s", work.State, judge.State)
					}
				case seam.DAGActionRetryAt:
					if work.State != "pending" || work.Pending == nil || work.Pending.MemberIndex == nil || *work.Pending.MemberIndex != 0 {
						t.Fatalf("retry not retained: %+v", work)
					}
				case seam.DAGActionCancelTask:
					if work.State != "cancelled" || judge.State != "cancelled" {
						t.Fatalf("cancelled states %s / %s", work.State, judge.State)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A running sibling keeps the run running, so only the changed attempt/task
// state can cause Reconcile's private copy to be saved.
func TestWorkerHoldTransitionPersistsWithRunningSibling(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, run, task, _ := taskStore("", "a")
	s.homes = h
	task.State, task.Current = "running", "held-attempt"
	task.Attempts = []*attemptDoc{{ID: task.Current, State: "running", OperationID: "op-held", ConfigRevision: 1, CreatedAt: now()}}
	sibling := &taskDoc{ID: "sibling", State: "running", Current: "sibling-attempt", Attempts: []*attemptDoc{{ID: "sibling-attempt", State: "running", ConfigRevision: 1, CreatedAt: now()}}}
	run.CreatedAt, run.State, run.Tasks = now(), "running", []*taskDoc{task, sibling}
	run.Holds = []*holdDoc{{ID: "hold", AttemptID: task.Current, State: holdOpen}}
	if err := s.insert(run); err != nil {
		t.Fatal(err)
	}
	if err := s.mutate(run.RunID, func(copy *runDoc) error {
		changed := s.applyObserved(copy, observed{attempt: task.Current, operation: "op-held", invoked: true})
		if refreshRunState(copy) {
			changed = true
		}
		if !changed {
			return errNoChange
		}
		copy.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened := &Store{homes: h, log: s.log}
	if err := reopened.read(run.RunID, func(saved *runDoc) error {
		if saved.State != "running" || saved.task(task.ID).State != "held" || saved.task(task.ID).Attempts[0].State != "held" {
			t.Fatalf("reopened states: %+v", saved)
		}
		counts := summarize(saved).Progress
		if counts.Held != 1 || counts.Active != 1 {
			t.Fatalf("projected counts: %+v", counts)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
