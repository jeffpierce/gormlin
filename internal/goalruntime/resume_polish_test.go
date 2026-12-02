package goalruntime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func assertResumeChanged(t *testing.T, f resumeFixture, effect kickoffEffect, err error, cause string) {
	t.Helper()
	var changed resumeStateChanged
	if !errors.As(err, &changed) || effect.Disposition != "state_changed" || !strings.Contains(err.Error(), cause) {
		t.Errorf("Resume effect=%+v err=%v, want state_changed naming %q", effect, err, cause)
	}
	for _, line := range strings.Split(f.logs.String(), "\n") {
		if strings.Contains(line, "goal resume refused") {
			t.Errorf("lifecycle change logged as a refusal: %s", line)
		}
		if strings.Contains(line, `level=INFO msg="goal resume continuation state changed"`) && strings.Contains(line, cause) {
			return
		}
	}
	t.Errorf("no state_changed INFO naming %q", cause)
}

func TestGoalPolishStopFenceOvertakesResumeBeforeBoundary(t *testing.T) {
	f := newResumeFixture(t)
	defer f.store.EndGoalStop(f.created.GoalID)
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		race := &boundaryRaceStore{Store: f.conversations, before: func() {
			if _, e := f.store.BeginGoalStop(receipt.GoalID, f.caller); e != nil {
				t.Fatal(e)
			}
		}}
		return f.rt.ResumeKickoff(ctx, ctx, race, receipt, f.caller, syntheticChildRoute)
	})
	assertResumeChanged(t, f, effect, err, "A Stop of this goal is in flight.")
}

func TestGoalPolishRecoveryReportsLaterDecisionWaitingNotJoined(t *testing.T) {
	f := newResumeFixture(t)
	var kickoffErr error
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		d, e := f.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{
			GoalID: receipt.GoalID, BoundaryOperationID: "terminal-turn", OperatorStop: true,
		})
		if e != nil || d.Outcome != seam.GoalBoundaryAwaitOperator {
			t.Fatalf("turn decision: %+v %v", d, e)
		}
		kickoffErr = f.rt.ResumeKickoff(ctx, ctx, f.conversations, receipt, f.caller, syntheticChildRoute)
		return kickoffErr
	})
	var waiting ResumeNotStarted
	if err != nil || !errors.As(kickoffErr, &waiting) || waiting.Joined || effect.Joined ||
		!strings.Contains(f.logs.String(), "cause_code=waiting_for_operator") {
		t.Fatalf("Resume reported %+v, kickoff %v, err %v; want waiting_for_operator, not joined", effect, kickoffErr, err)
	}
}

type pauseRaceAdmitter struct {
	*conversation.Store
	admit func(context.Context, conversation.WakeAdmissionCommitHook) error
}

func (s *pauseRaceAdmitter) AdmitWake(ctx context.Context, _ *conversation.WorkProducer, _ seam.WakeCreateCommand, hooks ...conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	return seam.WakeAdmission{}, s.admit(ctx, hooks[0])
}

func TestGoalPolishLaterResumeOvertakesAnUnboundWake(t *testing.T) {
	f := newResumeFixture(t)
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		race := &pauseRaceAdmitter{Store: f.conversations, admit: func(ctx context.Context, hook conversation.WakeAdmissionCommitHook) error {
			caller := f.caller
			caller.DeferKickoff = true
			paused, e := f.rt.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: receipt.GoalID, GoalRevision: receipt.Revision, CommandID: "pause-b", Action: seam.GoalPause}, caller)
			if e != nil {
				t.Fatal(e)
			}
			bindErr := hook(ctx, seam.WakeAdmission{WorkOriginID: "old-wake"})
			if !errors.Is(bindErr, goals.ErrContinuationInactive) {
				t.Fatalf("the paused goal should refuse A's binding: %v", bindErr)
			}
			later, e := f.rt.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: receipt.GoalID, GoalRevision: paused.Revision, CommandID: "resume-c", Action: seam.GoalResume}, caller)
			if e != nil {
				t.Fatal(e)
			}
			if e = f.rt.ResumeKickoff(ctx, ctx, f.conversations, later, caller, syntheticChildRoute); e != nil {
				t.Fatalf("C should bind a wake: %v", e)
			}
			return bindErr
		}}
		return f.rt.ResumeKickoff(ctx, ctx, race, receipt, f.caller, syntheticChildRoute)
	})
	assertResumeChanged(t, f, effect, err, "A later resume command resume-c")
}
