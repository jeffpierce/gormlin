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
// The person's own message in that same conversation runs by itself; it
// releases none of the held work, and review feedback the host queued in the
// person's name is held like any other wake.
func TestPausedGoalHoldsWokenChildTurns(t *testing.T) {
	r := newGoalAdmissionRig(t, []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "100000", Unit: "tokens"}})
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.expect("before the pause", 3, 3300)
	calls := r.adapter.callCount()

	r.apply("pause", seam.GoalPause)
	coord, _ := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	queueFrom(r, "child-conversation", "helper", seam.InboxOriginJob, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	// Review feedback is queued by the host with the person's origin (the
	// review replay contract); it is still woken work, not the person typing.
	queueFrom(r, "child-conversation", "helper", seam.InboxOriginOperator, "review feedback")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	if got := r.adapter.callCount(); got != calls {
		t.Fatalf("a paused goal's child sent %d provider requests", got-calls)
	}
	if left := r.store.pending("child-conversation"); left != 3 {
		t.Fatalf("held child conversation has %d queued items, want all three woken items still queued", left)
	}
	if finished := finishedItems(r); len(finished) != 0 {
		t.Fatalf("held items were settled: %v", finished)
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	if len(notices) != 1 || notices[0].Message != "Held: the goal that started this is paused. It picks up when the goal is resumed." ||
		notices[0].Code != string(seam.CodeGoalNotActive) {
		t.Fatalf("held child conversation notices %+v, want one plain-words hold", notices)
	}

	// The person's own message in the same subagent conversation runs by
	// itself. It is not counted while the goal is paused (as in the goal's own
	// conversation), and the held work stays queued behind it.
	_, typed := queueFrom(r, "child-conversation", "helper", seam.InboxOriginOperator, "")
	r.a.startInboxTurn(coord)
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the person's message in a held conversation did not run")
	}
	if finished := finishedItems(r); !slices.Equal(finished, []seam.OpaqueID{typed}) {
		t.Fatalf("the person's turn delivered %v, want only their own message %s", finished, typed)
	}
	if left := r.store.pending("child-conversation"); left != 3 {
		t.Fatalf("the person's turn took held work: %d items still queued, want 3", left)
	}
	r.noTurn("child-conversation")
	r.expect("the person's message while paused", 3, 3300)

	// Resuming releases the held work, which runs and counts.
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

// Stop retains the queued item and the child conversation records why.
func TestStoppedGoalKeepsHeldWorkWithItsOwnNotice(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.expect("before the pause", 2, 2200)

	r.apply("pause", seam.GoalPause)
	coord, held := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")

	r.apply("stop", seam.GoalStop)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		notices, _ := r.store.ListConversationNotices(r.ctx, coord)
		if len(notices) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.noTurn("child-conversation")
	if left := r.store.pending("child-conversation"); left != 1 || len(finishedItems(r)) != 0 {
		t.Fatalf("stopped goal settled held item %s, pending %d, finished %v", held, left, finishedItems(r))
	}
	r.expect("after Stop", 2, 2200)
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	want := []string{"Held: the goal that started this is paused. It picks up when the goal is resumed.",
		"Held: the goal that started this was stopped. The waiting work stays in this inbox."}
	var got []string
	for _, n := range notices {
		got = append(got, n.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("child conversation notices %q, want %q", got, want)
	}
}

// The saved Stop holds the item even if the process missed the Stop notice.
func TestStopNoticeMissedAtExitIsPostedAfterRestart(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.apply("pause", seam.GoalPause)
	coord, held := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")

	r.a.Close() // exits before the stop's release reaches the inbox
	r.apply("stop", seam.GoalStop)
	r.restart()
	if err := r.a.resumeInbox(r.ctx, coord); err != nil {
		t.Fatal(err)
	}
	r.a.activeWG.Wait()
	r.noTurn("child-conversation")
	if left := r.store.pending("child-conversation"); left != 1 || len(finishedItems(r)) != 0 {
		t.Fatalf("restart settled held item %s, pending %d, finished %v", held, left, finishedItems(r))
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	want := []string{"Held: the goal that started this is paused. It picks up when the goal is resumed.",
		"Held: the goal that started this was stopped. The waiting work stays in this inbox."}
	var got []string
	for _, n := range notices {
		got = append(got, n.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("child conversation notices %q, want %q", got, want)
	}
}

// Woken work in the conversation of a goal that already ended was never held
// there, so completion lets it start with no "Released" notice.
func TestWorkAfterTheGoalEndedIsNotCalledReleased(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	_, err := r.goals.ApplyGoal(r.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "complete",
		Action: seam.GoalComplete, GoalID: r.goal.GoalID, GoalRevision: r.accounting().Revision, Completion: &seam.GoalCompletion{Summary: "finished"}},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	coord := r.queue("child-conversation", "helper", seam.InboxOriginAgent)
	r.a.startInboxTurn(coord)
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the woken turn did not run")
	}
	if notices, _ := r.store.ListConversationNotices(r.ctx, coord); len(notices) != 0 {
		t.Fatalf("work woken after the goal ended was given notices %+v, want none", notices)
	}
}

// A held conversation's running turn takes only the person's own input at a
// tool round; the woken work queued there stays held.
func TestHeldChildConversationsToolRoundTakesOnlyThePersonsInput(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	// Every turn has ended and nothing else is running, so the store can be
	// swapped for one that records what the tool rounds ask for.
	r.a.activeWG.Wait()
	scoped := &scopedInboxRecorder{goalAdmissionStore: r.store}
	r.a.store = scoped
	job := &dispatchJob{op: &opState{conversationID: "child-conversation", operationID: seam.NewOpaqueID()}}

	if err := r.a.prepareInboxBoundary(r.ctx, job, &seam.WorkingTurnSequence{}); err != nil {
		t.Fatal(err)
	}
	r.apply("pause", seam.GoalPause)
	if err := r.a.prepareInboxBoundary(r.ctx, job, &seam.WorkingTurnSequence{}); err != nil {
		t.Fatal(err)
	}
	r.apply("resume", seam.GoalResume)
	if err := r.a.prepareInboxBoundary(r.ctx, job, &seam.WorkingTurnSequence{}); err != nil {
		t.Fatal(err)
	}
	if want := []seam.InboxScope{seam.InboxScopeAll, seam.InboxScopeDirectOperator, seam.InboxScopeAll}; !slices.Equal(scoped.scopes(), want) {
		t.Fatalf("tool rounds asked for %q, want %q", scoped.scopes(), want)
	}
}
