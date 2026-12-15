package message

import (
	"context"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClaimedChildWakeReturnsToQueueWhenGoalPauses(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	queue := &goalWakeInboxRecorder{goalAdmissionStore: r.store}
	r.a.store = queue
	writes := &goalWakeUsageRecorder{goalAdmissionUsage: r.usage}
	r.a.usageStore = writes
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.a.activeWG.Wait()
	calls := r.adapter.callCount()
	writes.afterBegin = func(ctx context.Context) error {
		_, err := r.goals.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause-after-claim",
			GoalID: r.goal.GoalID, GoalRevision: r.goal.Revision, Action: seam.GoalPause},
			seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
		return err
	}
	coord, item := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	waitTurn(r, "the automatic claim returned after pause")
	if r.adapter.callCount() != calls || !slices.Equal(queue.returned, []seam.OpaqueID{item}) || r.store.pending("child-conversation") != 1 {
		t.Fatalf("late pause: provider delta=%d returned=%v pending=%d", r.adapter.callCount()-calls, queue.returned, r.store.pending("child-conversation"))
	}
}

type goalWakeInboxRecorder struct {
	*goalAdmissionStore
	returned []seam.OpaqueID
}

func (s *goalWakeInboxRecorder) FinishInbox(ctx context.Context, ids []seam.OpaqueID, op seam.OpaqueID, state seam.InboxState, cause string) error {
	if state == seam.InboxStatePending {
		s.returned = append(s.returned, ids...)
		return nil
	}
	return s.goalAdmissionStore.FinishInbox(ctx, ids, op, state, cause)
}

type goalWakeUsageRecorder struct {
	*goalAdmissionUsage
	afterBegin func(context.Context) error
}

func (s *goalWakeUsageRecorder) BeginAttempt(ctx context.Context, attr seam.UsageAttribution) error {
	if err := s.goalAdmissionUsage.BeginAttempt(ctx, attr); err != nil {
		return err
	}
	if s.afterBegin != nil {
		return s.afterBegin(ctx)
	}
	return nil
}

func TestDelegatedSettlementHoldsNextAutomaticWake(t *testing.T) {
	for _, test := range []struct {
		name   string
		budget seam.GoalBudget
	}{
		{"tokens", seam.GoalBudget{BudgetID: "limit", Kind: seam.GoalBudgetTokens, Limit: "2500", Unit: "tokens"}},
		{"spend", seam.GoalBudget{BudgetID: "limit", Kind: seam.GoalBudgetSpend, Limit: "0.25", Unit: "USD", Basis: seam.GoalBudgetEstimatedAPICost}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := newGoalAdmissionRig(t, []seam.GoalBudget{test.budget})
			lead := r.turn("goal-conversation", "lead")
			r.spawn(lead, "origin-child")
			r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
			r.report(900, 100)
			r.wake("child-conversation", "helper", seam.InboxOriginAgent)
			if state := r.accounting().State; state != seam.GoalBudgetExhausted {
				t.Fatalf("state at wake settlement = %s; want out of budget", state)
			}
			calls := r.adapter.callCount()
			coord, _ := queueFrom(r, "child-conversation", "helper", seam.InboxOriginJob, "")
			r.a.startInboxTurn(coord)
			r.noTurn("child-conversation")
			if r.adapter.callCount() != calls || r.store.pending("child-conversation") != 1 {
				t.Fatal("the next automatic wake was sent or removed")
			}
		})
	}
}

func TestStopKeepsAutomaticChildWakeQueued(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.apply("pause", seam.GoalPause)
	coord, _ := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	calls := r.adapter.callCount()
	r.apply("stop", seam.GoalStop)
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	if r.adapter.callCount() != calls || r.store.pending("child-conversation") != 1 {
		t.Fatal("Stop sent or removed held automatic work")
	}
}

// A conversation two goals' children share cannot be given to either goal: a
// turn woken there is recorded as unallocated on both, and their accounting
// reads partial instead of complete.
func TestWokenTurnInASharedChildConversationIsUnallocated(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	second := r.createGoal("other-conversation", "lead", nil)
	lead := r.turn("goal-conversation", "lead")
	otherLead := r.turn("other-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.spawn(otherLead, "origin-other-child")
	r.work("child-conversation", "helper", goalAdmissionChild(otherLead, "origin-other-child"))
	r.expect("before the shared wake", 2, 2200)

	woken := r.wake("child-conversation", "helper", seam.InboxOriginAgent)
	attempts := r.usage.attempts(woken)
	if len(attempts) != 1 {
		t.Fatalf("the woken turn made %d requests, want 1", len(attempts))
	}
	for _, goalID := range []seam.OpaqueID{r.goal.GoalID, second.GoalID} {
		view := r.view(goalID)
		if !slices.Equal(view.UnallocatedUsageAttemptIDs, attempts) || view.Accounting.Coverage == "complete" {
			t.Fatalf("goal %s: unallocated %v coverage %s, want %v and not complete", goalID, view.UnallocatedUsageAttemptIDs, view.Accounting.Coverage, attempts)
		}
		for _, counted := range view.Accounting.Attempts {
			if counted.OperationID == woken {
				t.Fatalf("goal %s counted the shared conversation's turn", goalID)
			}
		}
	}
}
