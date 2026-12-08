package message

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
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

// Stopping a goal that holds its subagents' woken work lets that work run,
// as it did before goals held it, outside the stopped goal's budget. The
// release is its own step, and the child conversation says why it started.
func TestStoppedGoalReleasesHeldWorkWithItsOwnReceipt(t *testing.T) {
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
	var released seam.OpaqueID
	select {
	case released = <-r.terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped goal did not release its child's held work")
	}
	if finished := finishedItems(r); !slices.Equal(finished, []seam.OpaqueID{held}) {
		t.Fatalf("the released turn delivered %v, want the held item %s", finished, held)
	}
	view := r.accounting()
	for _, attempt := range view.Accounting.Attempts {
		if attempt.OperationID == released {
			t.Fatalf("the stopped goal counted the work it released: %+v", attempt)
		}
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	want := []string{"Held: the goal that started this is paused. It picks up when the goal is resumed.",
		"Released: the goal that started this was stopped. The waiting work runs now and does not count toward that goal."}
	var got []string
	for _, n := range notices {
		got = append(got, n.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("child conversation notices %q, want %q", got, want)
	}
}

// The process can exit after Stop is saved and before the held work it let go
// starts. That work is still queued; when it starts after the restart, the
// child conversation is still told it was released and why, once.
func TestReleaseNoticeMissedAtExitIsPostedWhenTheWorkStarts(t *testing.T) {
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
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the released work did not start after the restart")
	}
	if finished := finishedItems(r); !slices.Equal(finished, []seam.OpaqueID{held}) {
		t.Fatalf("the restarted turn delivered %v, want the held item %s", finished, held)
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	want := []string{"Held: the goal that started this is paused. It picks up when the goal is resumed.",
		"Released: the goal that started this was stopped. The waiting work runs now and does not count toward that goal."}
	var got []string
	for _, n := range notices {
		got = append(got, n.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("child conversation notices %q, want %q", got, want)
	}
}

// Woken work in the conversation of a goal that already ended was never held
// there, so it starts with no "Released" notice.
func TestWorkAfterTheGoalEndedIsNotCalledReleased(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.apply("stop", seam.GoalStop)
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

// A goal usage write that fails leaves the goal's accounting reading partial,
// never complete: the request is sent and the attempt is marked unallocated.
func TestFailedGoalUsageWriteLeavesAccountingPartial(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	r.turn("goal-conversation", "lead")
	r.expect("before the failed write", 1, 1100)
	r.a.goalUsage = failingMembership{GoalUsageMembershipWriter: r.goals}
	op := r.turn("goal-conversation", "lead")
	attempts := r.usage.attempts(op)
	if len(attempts) != 1 {
		t.Fatalf("the turn made %d requests, want 1 sent despite the failed write", len(attempts))
	}
	view := r.accounting()
	if view.Accounting.Coverage == "complete" || !slices.Contains(view.UnallocatedUsageAttemptIDs, attempts[0]) {
		t.Fatalf("after a failed usage write: coverage %s, unallocated %v; want partial with %s", view.Accounting.Coverage, view.UnallocatedUsageAttemptIDs, attempts[0])
	}
}

// When the goal can neither count a request nor durably mark it unallocated,
// the request is not sent: a request sent with no written trace on the goal
// would leave its accounting reading complete. The turn ends with the write's
// own cause.
func TestUnwrittenGoalAccountingKeepsTheRequestUnsent(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	r.turn("goal-conversation", "lead")
	r.expect("before the failed writes", 1, 1100)
	sent := r.countSends()
	r.a.goalUsage = unwritableGoal{r.goals}
	r.turn("goal-conversation", "lead")
	if got := sent(); got != 0 {
		t.Fatalf("%d requests went out with no written goal accounting, want none", got)
	}
	view := r.accounting()
	if view.Accounting.Coverage != "complete" || len(view.UnallocatedUsageAttemptIDs) != 0 {
		t.Fatalf("after the unsent request: coverage %s, unallocated %v; want the earlier complete accounting unchanged", view.Accounting.Coverage, view.UnallocatedUsageAttemptIDs)
	}
}

// A woken turn whose usage belongs to no single goal is sent only once each
// goal has the unallocated mark written.
func TestUnwrittenUnallocatedMarkKeepsTheWokenRequestUnsent(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	r.createGoal("other-conversation", "lead", nil)
	lead := r.turn("goal-conversation", "lead")
	otherLead := r.turn("other-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.spawn(otherLead, "origin-other-child")
	r.work("child-conversation", "helper", goalAdmissionChild(otherLead, "origin-other-child"))
	sent := r.countSends()
	r.a.goalUsage = unwritableGoal{r.goals}
	r.wake("child-conversation", "helper", seam.InboxOriginAgent)
	if got := sent(); got != 0 {
		t.Fatalf("%d requests went out with no unallocated mark written, want none", got)
	}
}

// unwritableGoal is a goal store that cannot write at all: neither the usage
// membership nor the unallocated mark lands.
type unwritableGoal struct {
	seam.GoalUsageMembershipWriter
}

func (unwritableGoal) AttributeUsageAttempt(context.Context, seam.OpaqueID, uint64, seam.OpaqueID, string) error {
	return errors.New("goal file write failed")
}

func (unwritableGoal) RecordUnallocatedUsageAttempt(context.Context, seam.OpaqueID, seam.OpaqueID, string) error {
	return errors.New("goal file write failed")
}

// failingMembership refuses every usage membership write, as a goal store
// that cannot write does; the unallocated marker still reaches the store.
type failingMembership struct {
	seam.GoalUsageMembershipWriter
}

func (failingMembership) AttributeUsageAttempt(context.Context, seam.OpaqueID, uint64, seam.OpaqueID, string) error {
	return errors.New("goal file write failed")
}

func (f failingMembership) RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt seam.OpaqueID, reason string) error {
	return f.GoalUsageMembershipWriter.(seam.GoalUsageUnallocatedWriter).RecordUnallocatedUsageAttempt(ctx, goalID, attempt, reason)
}

// scopedInboxRecorder records which items each tool round asked the inbox for.
type scopedInboxRecorder struct {
	*goalAdmissionStore
	askedMu sync.Mutex
	asked   []seam.InboxScope
}

func (s *scopedInboxRecorder) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, revision uint64) (seam.InboxBatch, error) {
	return s.PrepareInboxTurnScoped(ctx, target, revision, seam.InboxScopeAll)
}

func (s *scopedInboxRecorder) PrepareInboxTurnScoped(_ context.Context, _ seam.LiveControlTarget, _ uint64, scope seam.InboxScope) (seam.InboxBatch, error) {
	s.askedMu.Lock()
	s.asked = append(s.asked, scope)
	s.askedMu.Unlock()
	return seam.InboxBatch{}, nil
}

func (s *scopedInboxRecorder) scopes() []seam.InboxScope {
	s.askedMu.Lock()
	defer s.askedMu.Unlock()
	return slices.Clone(s.asked)
}

// queueFrom queues one item from a given origin and source and returns its
// conversation's coordinate and the item's id.
func queueFrom(r *goalAdmissionRig, conversation, agent seam.OpaqueID, origin seam.InboxOrigin, source string) (seam.AttachmentCoordinate, seam.OpaqueID) {
	r.t.Helper()
	coord := r.endpoint
	coord.ConversationID = conversation
	cmd := r.command(conversation, agent, &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord})
	id := seam.NewOpaqueID()
	r.store.queue(seam.InboxItem{ItemID: id, ConversationID: conversation, Origin: origin, SourceRef: source, State: seam.InboxStatePending, Content: cmd.Input, Send: &cmd})
	r.a.rememberInboxOwner(coord)
	return coord, id
}

func finishedItems(r *goalAdmissionRig) []seam.OpaqueID {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	return slices.Clone(r.store.finished)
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
