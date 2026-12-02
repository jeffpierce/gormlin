package goalruntime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The goal's own turn ends between the Resume's reconcile and its boundary and joins input already queued:
// that input carries the goal forward, so the Resume joins it.
func TestResumeOvertakenByJoinInboxBoundaryJoins(t *testing.T) {
	f := newResumeFixture(t)
	var turn seam.GoalContinuationDecision
	var kickoffErr error
	effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
		race := &boundaryRaceStore{Store: f.conversations, before: func() {
			var e error
			turn, e = f.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: receipt.GoalID, BoundaryOperationID: "turn-op",
				PendingInboxItemIDs: []seam.OpaqueID{"queued-item"}})
			if e != nil {
				t.Errorf("turn boundary: %v", e)
			}
		}}
		kickoffErr = f.rt.ResumeKickoff(ctx, ctx, race, receipt, f.caller, syntheticChildRoute)
		return kickoffErr
	})
	if turn.Outcome != seam.GoalBoundaryJoinInbox {
		t.Fatalf("the turn boundary did not decide join_inbox first: %+v", turn)
	}
	var joined ResumeNotStarted
	if err != nil || !errors.As(kickoffErr, &joined) || !joined.Joined || !effect.Joined {
		t.Fatalf("Resume reply err=%v kickoff=%v effect=%+v, want success joined", err, kickoffErr, effect)
	}
	out := f.logs.String()
	if strings.Contains(out, "level=ERROR") || !strings.Contains(out, `level=INFO msg="goal resume joined a running continuation"`) ||
		!strings.Contains(out, "decision_id="+string(turn.DecisionID)) {
		t.Fatalf("log: want the joined INFO line naming %s and no ERROR:\n%s", turn.DecisionID, out)
	}
}

// The goal's own turn ends between the Resume's reconcile and its boundary, but its decision parks the
// goal or does not continue it. The Resume joins nothing: it answers that decision the way it would answer
// its own (waiting with the existing cause, or state changed), and never claims a continuation is running.
func TestResumeOvertakenByParkingBoundaryDoesNotClaimJoin(t *testing.T) {
	cases := []struct {
		name    string
		obs     seam.GoalContinuationObservation
		outcome string
		waiting string // resumeWaiting cause_code; empty means resumeChanged
	}{
		{"operator_stop", seam.GoalContinuationObservation{OperatorStop: true}, seam.GoalBoundaryAwaitOperator, "waiting_for_operator"},
		{"child_work", seam.GoalContinuationObservation{OutstandingChildWork: []seam.OpaqueID{"child-origin"}}, seam.GoalBoundaryAwaitChildren, "waiting_for_child_work"},
		{"host_shutdown", seam.GoalContinuationObservation{HostShutdown: true}, seam.GoalBoundaryInterruptedByHostShutdown, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			ctx := context.Background()
			var turn seam.GoalContinuationDecision
			var kickoffErr error
			effect, err := f.pauseAndResume(t, func(ctx context.Context, receipt seam.GoalReceipt) error {
				race := &boundaryRaceStore{Store: f.conversations, before: func() {
					obs := tc.obs
					obs.GoalID, obs.BoundaryOperationID = receipt.GoalID, "turn-op"
					var e error
					if turn, e = f.store.EvaluateGoalBoundary(ctx, obs); e != nil {
						t.Errorf("turn boundary: %v", e)
					}
				}}
				kickoffErr = f.rt.ResumeKickoff(ctx, ctx, race, receipt, f.caller, syntheticChildRoute)
				return kickoffErr
			})
			if turn.DecisionID == "" || string(turn.Outcome) != tc.outcome {
				t.Fatalf("the turn boundary did not decide %s first: %+v", tc.outcome, turn)
			}
			if effect.Joined || (tc.waiting != "" && err != nil) || (tc.waiting == "" && effect.Disposition != "state_changed") {
				t.Fatalf("Resume reply err=%v kickoff=%v effect=%+v, want not joined (waiting: success; otherwise state_changed)", err, kickoffErr, effect)
			}
			out := f.logs.String()
			if strings.Contains(out, "level=ERROR") || strings.Contains(out, "goal resume joined a running continuation") {
				t.Fatalf("a Resume overtaken by a %s decision logged ERROR or a join:\n%s", tc.outcome, out)
			}
			if tc.waiting != "" {
				var waiting ResumeNotStarted
				if !errors.As(kickoffErr, &waiting) || waiting.Joined {
					t.Fatalf("kickoff=%T %v, want ResumeNotStarted not joined", kickoffErr, kickoffErr)
				}
				if !strings.Contains(out, `level=INFO msg="goal resume continuation waiting"`) || !strings.Contains(out, "cause_code="+tc.waiting) ||
					!strings.Contains(out, "decision_id="+string(turn.DecisionID)) {
					t.Fatalf("log omitted the waiting line for %s naming %s:\n%s", tc.waiting, turn.DecisionID, out)
				}
			} else {
				var changed resumeStateChanged
				if !errors.As(kickoffErr, &changed) {
					t.Fatalf("kickoff=%T %v, want resumeStateChanged", kickoffErr, kickoffErr)
				}
				if !strings.Contains(out, `level=INFO msg="goal resume continuation state changed"`) || !strings.Contains(out, "decision_id="+string(turn.DecisionID)) {
					t.Fatalf("log omitted the state-changed line naming %s:\n%s", turn.DecisionID, out)
				}
			}
			wakes, err := f.conversations.ReadPendingWakes(ctx, f.chat.StandingAgentID, f.chat.ConversationID, 0, 10)
			if err != nil || len(wakes.Wakes) != 0 {
				t.Fatalf("pending wakes=%d err=%v, want 0: nothing continues the goal", len(wakes.Wakes), err)
			}
		})
	}
}
