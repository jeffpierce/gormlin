package goalruntime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeCommandOutcomeDistinctions(t *testing.T) {
	kickoffFault := errors.New("provider route selection failed")
	ownerBlock := &seam.GoalBlocker{Kind: "missing_input", Cause: "The operator must supply the approval."}
	for _, tt := range []struct {
		name       string
		observe    *seam.GoalContinuationObservation
		kickoffErr error
		agent      bool
		humanAsk   bool
		wantState  seam.GoalState
		wantCode   seam.Code
		wantCause  string
	}{
		{name: "already running", kickoffErr: ResumeNotStarted{Cause: "a continuation is already running"}, wantState: seam.GoalActive},
		{name: "joins queued input at the operator's request", agent: true, humanAsk: true, wantState: seam.GoalActive,
			observe: &seam.GoalContinuationObservation{PendingInboxItemIDs: []seam.OpaqueID{"queued"}}},
		{name: "boundary blocks again", wantState: seam.GoalBlocked, wantCode: seam.CodeJobConflict, wantCause: ownerBlock.Cause,
			observe: &seam.GoalContinuationObservation{Blocker: ownerBlock}},
		{name: "kickoff fault is preserved even with a wait cause", wantState: seam.GoalBlocked, wantCode: seam.CodeRouteUnavailable,
			wantCause: kickoffFault.Error(), kickoffErr: errors.Join(ResumeNotStarted{Cause: "waiting"}, kickoffFault)},
		{name: "agent cannot resume an operator pause without a request", agent: true, wantState: seam.GoalPaused,
			wantCause: "the operator paused this goal"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			rt := New(goals.NewStore(h, originalTarget{}, nil), nil)
			operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
			coord := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
			spec := seam.GoalSpec{Objective: "test resume outcome", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
			created, err := rt.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
			if err != nil {
				t.Fatal(err)
			}
			command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: created.GoalID, CommandID: "pause", Action: seam.GoalPause}
			if _, err := rt.ApplyGoal(ctx, command, operator); err != nil {
				t.Fatal(err)
			}
			kickoffCalled := false
			rt.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
				kickoffCalled = true
				if tt.observe == nil {
					return tt.kickoffErr
				}
				obs := *tt.observe
				obs.GoalID, obs.BoundaryCommandID = receipt.GoalID, receipt.CommandID
				if _, err := rt.store.EvaluateGoalBoundary(ctx, obs); err != nil {
					t.Fatal(err)
				}
				view := seam.GoalView{Target: seam.GoalTarget{PrincipalID: caller.PrincipalID}}
				return rt.resumeOutcome(ctx, receipt, view, nil)
			})
			caller := operator
			if tt.agent {
				caller = seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p", StandingAgentID: "a", SourceConversationID: "c"}
				if tt.humanAsk {
					caller.DirectHumanRequest, caller.SourceHumanMessageID = true, "human-request"
				}
			}
			command.CommandID, command.Action = "resume", seam.GoalResume
			saved, resumeErr := rt.ApplyGoal(ctx, command, caller)
			if tt.wantState == seam.GoalPaused {
				if kickoffCalled || saved.ReceiptID != "" || resumeErr == nil || !strings.Contains(resumeErr.Error(), tt.wantCause) {
					t.Fatalf("unsaved refusal: receipt=%+v, error=%v, kickoff=%v", saved, resumeErr, kickoffCalled)
				}
			} else {
				if !kickoffCalled || saved.ReceiptID == "" || saved.State != seam.GoalActive {
					t.Fatalf("saved Resume: receipt=%+v, error=%v, kickoff=%v", saved, resumeErr, kickoffCalled)
				}
				outcome := seam.NewGoalCommandOutcome(saved, resumeErr)
				if tt.wantCode == "" {
					if outcome.FollowUpFailure != nil {
						t.Fatalf("saved success presented as a failure: %+v", outcome.FollowUpFailure)
					}
				} else if failure := outcome.FollowUpFailure; failure == nil || failure.Code != tt.wantCode || !strings.Contains(failure.Cause, tt.wantCause) {
					t.Fatalf("follow-up: %+v, want %s with cause %q", failure, tt.wantCode, tt.wantCause)
				}
			}
			page, err := rt.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p", Projection: seam.GoalReadCurrent})
			if err != nil || len(page.Goals) != 1 || page.Goals[0].State != tt.wantState {
				t.Fatalf("current state: %+v, %v, want %s", page, err, tt.wantState)
			}
			if tt.wantState == seam.GoalBlocked {
				blocker := page.Goals[0].Blocker
				if blocker == nil || !strings.Contains(blocker.Cause, tt.wantCause) {
					t.Fatalf("current blocker: %+v, want cause %q", blocker, tt.wantCause)
				}
				if tt.observe != nil && blocker.Kind != ownerBlock.Kind {
					t.Fatalf("boundary blocker was replaced: %+v", blocker)
				}
			}
		})
	}
}
