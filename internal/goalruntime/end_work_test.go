package goalruntime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The project lead's ruling, 2026-11-04 12:25: a stopped (or completed) goal takes all its
// outstanding work down; a paused goal lets running work finish and admits
// nothing new. Witnessed 2026-11-03: a superseded goal's 300 s background
// command job kept running.
func TestGoalEndCancelsCommandJobChildButHoldDoesNot(t *testing.T) {
	for _, tc := range []struct {
		action    seam.GoalAction
		wantCause string // empty: the job must be left running
	}{
		{seam.GoalStop, CauseGoalStopped},
		{seam.GoalComplete, CauseGoalCompleted},
		{seam.GoalPause, ""},
		{seam.GoalBlockAction, ""},
	} {
		t.Run(string(tc.action), func(t *testing.T) {
			ctx := context.Background()
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			rt := New(goals.NewStore(h, originalTarget{}, nil), nil)
			var cancelled []seam.JobTarget
			var cause string
			rt.SetChildJobCanceller(func(_ context.Context, _ seam.OpaqueID, job seam.JobTarget, c string) error {
				cancelled, cause = append(cancelled, job), c
				return nil
			})
			coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
			operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
			spec := seam.GoalSpec{Objective: "wait for the job", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
			apply := func(c seam.GoalCommand, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
				c.SchemaVersion = seam.SchemaGoalsApply
				return rt.ApplyGoal(ctx, c, caller)
			}
			created, err := apply(seam.GoalCommand{CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = rt.store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op1", PrincipalID: "p1",
				StandingAgentID: "a1", ConversationID: "c1", WorkRole: "primary"}); err != nil {
				t.Fatal(err)
			}
			job := seam.JobTarget{JobID: "job1", JobAttemptID: "attempt1"}
			body, err := json.Marshal(struct {
				Record seam.JobRecord `json:"record"`
			}{Record: seam.JobRecord{JobTarget: job}})
			if err != nil {
				t.Fatal(err)
			}
			if err = h.Jobs.Write(jobfiles.Job{ID: string(job.JobID), Kind: "command", State: jobfiles.StateRunning, Body: body}); err != nil {
				t.Fatal(err)
			}
			if _, found, err := rt.LinkGoalChildJobToParentOperation(ctx, "op1", job); err != nil || !found {
				t.Fatalf("link job: found=%v err=%v", found, err)
			}
			caller := operator
			command := seam.GoalCommand{CommandID: "k2", Action: tc.action, GoalID: created.GoalID, GoalRevision: created.Revision}
			if tc.action == seam.GoalComplete || tc.action == seam.GoalBlockAction {
				caller = seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceOperationID: "op1"}
				if tc.action == seam.GoalComplete {
					command.Completion = &seam.GoalCompletion{Summary: "done"}
				} else {
					command.Blocker = &seam.GoalBlocker{Kind: "other", Cause: "waiting"}
				}
			}
			if _, err = apply(command, caller); err != nil {
				t.Fatalf("%s: %v", tc.action, err)
			}
			if tc.wantCause == "" {
				if len(cancelled) != 0 {
					t.Fatalf("%s must let the running job finish, but cancelled %v", tc.action, cancelled)
				}
				// A paused goal also admits no new child work. A blocked one is the agent waiting for the
				// operator: work under it carries on, so it still admits children.
				other := seam.JobTarget{JobID: "job2", JobAttemptID: "a2"}
				otherBody, marshalErr := json.Marshal(struct {
					Record seam.JobRecord `json:"record"`
				}{Record: seam.JobRecord{JobTarget: other}})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				if writeErr := h.Jobs.Write(jobfiles.Job{ID: string(other.JobID), Kind: "command", State: jobfiles.StateRunning, Body: otherBody}); writeErr != nil {
					t.Fatal(writeErr)
				}
				_, _, err = rt.LinkGoalChildJobToParentOperation(ctx, "op1", other)
				if blocked := tc.action == seam.GoalBlockAction; blocked && err != nil {
					t.Fatalf("%s: a blocked goal refused a new command job child: %v", tc.action, err)
				} else if !blocked && err == nil {
					t.Fatalf("%s: a held goal admitted a new command job child", tc.action)
				}
				if tc.action == seam.GoalPause {
					// A fresh request in the same chat can launch an independent job.
					next, err := rt.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op2", PrincipalID: "p1",
						StandingAgentID: "a1", ConversationID: "c1", WorkRole: "primary"})
					if err != nil || next.Selected {
						t.Fatalf("new turn inherited paused goal: %+v, %v", next, err)
					}
					if _, linked, err := rt.LinkGoalChildJobToParentOperation(ctx, "op2", other); err != nil || linked {
						t.Fatalf("unrelated job after pause: linked=%v err=%v", linked, err)
					}
				}
				return
			}
			if len(cancelled) != 1 || cancelled[0] != job || cause != tc.wantCause {
				t.Fatalf("%s: cancelled %v with cause %q, want %v with %q", tc.action, cancelled, cause, job, tc.wantCause)
			}
		})
	}
}

type originalTarget struct{}

func (originalTarget) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original,
		SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}, nil
}
