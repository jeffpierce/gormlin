package message

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff's ruling (2026-12-07): a subagent's spending counts against its parent
// goal's budget, and a turn woken later in a subagent's own conversation (an
// agent message, a Jobs result, review feedback) is that subagent spending.
// Every turn here goes through request admission with a stub provider, and the
// parent goal's request count, tokens and spend are read from its accounting.
func TestWokenChildTurnsAreTheParentGoalsUsage(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.expect("the goal's own turn", 1, 1100)
	r.spawn(lead, "origin-child")
	child := r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.expect("a spawned child", 2, 2200)
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.expect("a Jobs worker", 3, 3300)
	r.spawn(child, "origin-grandchild")
	r.work("grandchild-conversation", "helper", goalAdmissionChild(child, "origin-grandchild"))
	r.expect("a grandchild", 4, 4400)

	// Turns woken later in each of their conversations count too.
	r.report(2000, 200)
	r.wake("child-conversation", "helper", seam.InboxOriginAgent)
	r.expect("an agent message woke the child", 5, 6600)
	r.report(3000, 300)
	r.wake("worker-conversation", "lead", seam.InboxOriginJob)
	r.expect("a Jobs result woke the worker", 6, 9900)
	r.report(4000, 400)
	r.wake("grandchild-conversation", "helper", seam.InboxOriginWake)
	r.expect("review feedback woke the grandchild", 7, 14300)

	// A conversation the goal never started is not the goal's work.
	other := r.wake("other-conversation", "lead", seam.InboxOriginAgent)
	r.expect("an unrelated conversation", 7, 14300)
	if attempts := r.usage.attempts(other); len(attempts) != 1 {
		t.Fatalf("the unrelated turn made %d requests, want 1", len(attempts))
	}
	for _, attempt := range r.accounting().Accounting.Attempts {
		if attempt.OperationID == other {
			t.Fatalf("the unrelated turn was counted against the goal: %+v", attempt)
		}
	}
}

// A paused or over-budget goal holds the turns woken in its subagents'
// conversations: the woken items stay queued, the child conversation says why
// in plain words, and nothing reaches the provider until the goal can run.
// The person's own messages are not held.
func TestPausedGoalHoldsWokenChildTurns(t *testing.T) {
	r := newGoalAdmissionRig(t, []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "100000", Unit: "tokens"}})
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.expect("before the pause", 3, 3300)
	calls := r.adapter.callCount()

	r.apply("pause", seam.GoalPause)
	coord := r.queue("child-conversation", "helper", seam.InboxOriginAgent)
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	r.queue("child-conversation", "helper", seam.InboxOriginJob)
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	if got := r.adapter.callCount(); got != calls {
		t.Fatalf("a paused goal's child sent %d provider requests", got-calls)
	}
	if left := r.store.pending("child-conversation"); left != 2 {
		t.Fatalf("held child conversation has %d queued items, want both woken items still queued", left)
	}
	r.store.mu.Lock()
	finished := slices.Clone(r.store.finished)
	r.store.mu.Unlock()
	if len(finished) != 0 {
		t.Fatalf("held items were settled: %v", finished)
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	if len(notices) != 1 || notices[0].Message != "Held: the goal that started this is paused. It picks up when the goal is resumed." ||
		notices[0].Code != string(seam.CodeGoalNotActive) {
		t.Fatalf("held child conversation notices %+v, want one plain-words hold", notices)
	}

	// The person's own message in a subagent's conversation runs; it is not
	// counted while the goal is paused, as the goal's own conversation isn't.
	r.wake("worker-conversation", "lead", seam.InboxOriginOperator)
	r.expect("the person's message while paused", 3, 3300)

	// Resuming releases the held turn, which runs and counts.
	r.apply("resume", seam.GoalResume)
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the resumed goal did not release its child's held turn")
	}
	if left := r.store.pending("child-conversation"); left != 0 {
		t.Fatalf("released child conversation still has %d queued items", left)
	}
	r.expect("the released turn", 4, 4400)

	// Out of budget holds the same way, with its own plain words.
	view := r.accounting()
	used := fmt.Sprint(*view.Accounting.Counters.TotalTokens + 200000)
	if _, err := r.goals.EvaluateGoalBoundary(r.ctx, seam.GoalContinuationObservation{GoalID: r.goal.GoalID, BoundaryOperationID: lead, ObservedAt: time.Now().UTC(),
		Budgets: []seam.GoalBudgetObservation{{BudgetID: "tokens", State: "exhausted", ObservedValue: &used, Unit: "tokens", Coverage: "complete", ObservedAt: time.Now().UTC(), LinkedRequests: 4}}}); err != nil {
		t.Fatal(err)
	}
	if state := r.accounting().State; state != seam.GoalBudgetExhausted {
		t.Fatalf("over the limit: goal state %s", state)
	}
	calls = r.adapter.callCount()
	coord = r.queue("worker-conversation", "lead", seam.InboxOriginJob)
	r.a.startInboxTurn(coord)
	r.noTurn("worker-conversation")
	if got := r.adapter.callCount(); got != calls || r.store.pending("worker-conversation") != 1 {
		t.Fatalf("an out-of-budget goal's worker ran: %d requests, %d queued", got-calls, r.store.pending("worker-conversation"))
	}
	notices, _ = r.store.ListConversationNotices(r.ctx, coord)
	if len(notices) != 1 || notices[0].Message != "Held: the goal that started this is out of budget. It picks up when the goal has budget again." {
		t.Fatalf("out-of-budget worker notices %+v", notices)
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
