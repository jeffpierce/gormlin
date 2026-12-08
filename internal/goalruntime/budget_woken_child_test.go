package goalruntime

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// wokenChildFixture is one goal with a spawned child, a Jobs worker started
// from the goal's turn, and a grandchild, each linked and captured the way the
// host does it (see TestGoalBudgetCountsSubagentSpend).
type wokenChildFixture struct {
	t        *testing.T
	ctx      context.Context
	r        *Runtime
	usage    *recordedUsage
	goal     seam.GoalReceipt
	dir      string
	operator seam.GoalCommandContext
	lead     seam.GoalExecutionSnapshot
	child    seam.GoalExecutionSnapshot
	attempts int
}

func newWokenChildFixture(t *testing.T, limit string) *wokenChildFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	h, err := homestest.Open(t, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &wokenChildFixture{t: t, ctx: ctx, dir: dir, r: New(goals.NewStore(h, originalTarget{}, nil), nil), usage: &recordedUsage{views: map[seam.OpaqueID]seam.UsageAttemptView{}},
		operator: seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}}
	f.r.SetUsageReader(f.usage)
	coord := seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "lead", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "ship the pilot", Target: seam.GoalTarget{StandingAgentID: "lead", Original: coord},
		Budgets: []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: limit, Unit: "tokens"}}}
	created, err := f.r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, f.operator)
	if err != nil {
		t.Fatal(err)
	}
	f.goal = created
	f.lead = f.selected(seam.GoalExecutionCapture{OperationID: "op-lead", StandingAgentID: "lead", ConversationID: "goal-conversation", WorkRole: "primary"})
	f.spawn(f.lead, "origin-child")
	f.child = f.selected(seam.GoalExecutionCapture{OperationID: "op-child", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-lead", InheritedWorkOriginID: "origin-child"})
	f.selected(seam.GoalExecutionCapture{OperationID: "op-worker", StandingAgentID: "lead", ConversationID: "worker-conversation", WorkRole: "delegated",
		DAGSource: &seam.DAGGoalSource{RunID: "run1", TaskID: "task1", AttemptID: "task-attempt-1", WorkOriginID: "origin-worker", OperationID: "op-worker",
			PrincipalID: "p1", CallerOperationID: "op-lead", CallerToolCallID: "call-1", ParentConversationID: "goal-conversation", ParentStandingAgentID: "lead"}})
	f.spawn(f.child, "origin-grandchild")
	f.selected(seam.GoalExecutionCapture{OperationID: "op-grandchild", StandingAgentID: "helper", ConversationID: "grandchild-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-child", InheritedWorkOriginID: "origin-grandchild"})
	return f
}

func (f *wokenChildFixture) capture(request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	request.PrincipalID = "p1"
	return f.r.CaptureGoalExecution(f.ctx, request)
}

func (f *wokenChildFixture) selected(request seam.GoalExecutionCapture) seam.GoalExecutionSnapshot {
	f.t.Helper()
	reply, err := f.capture(request)
	if err != nil || !reply.Selected || reply.Snapshot.GoalID != f.goal.GoalID {
		f.t.Fatalf("capture %s: %v %+v, want the goal %s", request.OperationID, err, reply, f.goal.GoalID)
	}
	return reply.Snapshot
}

func (f *wokenChildFixture) spawn(parent seam.GoalExecutionSnapshot, origin seam.OpaqueID) {
	f.t.Helper()
	if _, found, err := f.r.LinkGoalChildOriginToParentOperation(f.ctx, parent.OperationID, origin); err != nil || !found {
		f.t.Fatalf("link %s: %v found=%v", origin, err, found)
	}
	if err := f.r.ActivateGoalChild(f.ctx, parent, origin, func() error { return nil }); err != nil {
		f.t.Fatalf("enroll %s: %v", origin, err)
	}
}

// woken is a turn a wake (a child result, review feedback, a Jobs result, an
// agent message) or the operator starts in a conversation: the message
// authority captures it as primary work of the conversation's own agent.
func woken(op, agent, conversation seam.OpaqueID) seam.GoalExecutionCapture {
	return seam.GoalExecutionCapture{OperationID: op, StandingAgentID: agent, ConversationID: conversation, WorkRole: "primary"}
}

// request writes one request of the operation under its snapshot, as the
// message authority does, and reports its tokens to the usage store.
func (f *wokenChildFixture) request(s seam.GoalExecutionSnapshot, tokens int64) {
	f.t.Helper()
	f.attempts++
	attempt := seam.OpaqueID(fmt.Sprintf("attempt-%s-%d", s.OperationID, f.attempts))
	if err := f.r.AttributeUsageAttempt(f.ctx, s.GoalID, s.GoalRevision, attempt, s.WorkRole); err != nil {
		f.t.Fatalf("attribute %s: %v", attempt, err)
	}
	f.usage.views[attempt] = counted(string(attempt), 0, 0, tokens, 0)
}

func (f *wokenChildFixture) view() seam.GoalView {
	f.t.Helper()
	page, err := f.r.ReadGoal(f.ctx, seam.GoalReadQuery{GoalID: f.goal.GoalID, PrincipalID: "p1", StandingAgentID: "lead", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		f.t.Fatalf("read: %v", err)
	}
	return page.Goals[0]
}

func (f *wokenChildFixture) tokens(step string) seam.GoalBudgetObservation {
	f.t.Helper()
	view := f.view()
	for _, o := range f.r.budgetObservations(f.ctx, view, time.Now().UTC()) {
		if o.BudgetID == "tokens" {
			return o
		}
	}
	f.t.Fatalf("%s: no token budget observation", step)
	return seam.GoalBudgetObservation{}
}

func (f *wokenChildFixture) apply(id seam.OpaqueID, action seam.GoalAction) {
	f.t.Helper()
	if _, err := f.r.ApplyGoal(f.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: id, Action: action, GoalID: f.goal.GoalID, GoalRevision: f.view().Revision}, f.operator); err != nil {
		f.t.Fatalf("%s: %v", action, err)
	}
}

// Jeff's ruling (2026-12-07): a subagent's spending counts against its parent
// goal's budget. A turn woken later in a child's own conversation (a child
// result, review feedback, a Jobs result, an agent message) is that subagent
// spending too: it counts as the goal's delegated work, in a child's, a Jobs
// worker's and a grandchild's conversation, and after a restart.
func TestWokenChildTurnsCountAgainstTheGoal(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	f.request(f.lead, 100)
	want := int64(100)
	for i, c := range []struct{ agent, conversation, origin seam.OpaqueID }{
		{"helper", "child-conversation", "origin-child"},
		{"lead", "worker-conversation", "origin-worker"},
		{"helper", "grandchild-conversation", "origin-grandchild"},
	} {
		op := seam.OpaqueID(fmt.Sprintf("op-woken-%d", i))
		s := f.selected(woken(op, c.agent, c.conversation))
		if s.WorkRole != "delegated" || s.WorkOriginID != c.origin || s.GoalRevision != f.lead.GoalRevision || s.ConversationID != c.conversation {
			t.Fatalf("woken turn in %s: snapshot %+v, want the goal's delegated work of %s", c.conversation, s, c.origin)
		}
		// A second request of the same operation keeps its snapshot.
		if again := f.selected(woken(op, c.agent, c.conversation)); again.WorkOriginID != c.origin {
			t.Fatalf("second request of %s: %+v", op, again)
		}
		f.request(s, 1000)
		want += 1000
	}
	if o := f.tokens("woken turns"); o.Coverage != "complete" || o.LinkedRequests != 4 || valueOrEmpty(o.ObservedValue) != fmt.Sprint(want) {
		t.Fatalf("token budget %+v (value %s), want 4 requests, %d tokens, complete", o, valueOrEmpty(o.ObservedValue), want)
	}

	// The goal records its children's conversations, so a later process
	// attributes them without the first turns' in-memory snapshots.
	h, err := homestest.Open(t, f.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	restarted := &wokenChildFixture{t: t, ctx: f.ctx, r: New(goals.NewStore(h, originalTarget{}, nil), nil), goal: f.goal}
	if s := restarted.selected(woken("op-after-restart", "helper", "child-conversation")); s.WorkOriginID != "origin-child" || s.WorkRole != "delegated" {
		t.Fatalf("after restart: %+v", s)
	}

	// A conversation no goal's work ran in is not any goal's.
	if reply, err := f.capture(woken("op-elsewhere", "helper", "other-conversation")); err != nil || reply.Selected || len(reply.UnallocatedGoalIDs) != 0 {
		t.Fatalf("unrelated conversation: %v %+v", err, reply)
	}
}

// A paused goal, and a goal out of budget, hold the woken turns of its
// children until it can run again, and say so in plain words. Resume releases
// every held conversation. A turn the operator starts there while the goal is
// paused is not the goal's, exactly as in the goal's own conversation.
func TestPausedGoalHoldsWokenChildTurns(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	var mu sync.Mutex
	released := map[seam.OpaqueID][]seam.OpaqueID{}
	done := make(chan struct{}, 4)
	f.r.OnGoalChildConversationsReleased(func(release seam.GoalChildRelease) {
		mu.Lock()
		if release.Ended || release.ReceiptID != "" || release.State != seam.GoalActive {
			t.Errorf("resume released as %+v", release)
		}
		released[release.GoalID] = append(released[release.GoalID], release.Conversations...)
		mu.Unlock()
		done <- struct{}{}
	})
	hold := func(conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool) {
		t.Helper()
		goal, state, held, err := f.r.HoldGoalChildConversation(f.ctx, conversation)
		if err != nil {
			t.Fatal(err)
		}
		return goal, state, held
	}
	if _, _, held := hold("child-conversation"); held {
		t.Fatal("an active goal held its child's woken work")
	}
	f.apply("pause", seam.GoalPause)
	for _, conversation := range []seam.OpaqueID{"child-conversation", "worker-conversation", "grandchild-conversation"} {
		if goal, state, held := hold(conversation); !held || goal != f.goal.GoalID || state != seam.GoalPaused {
			t.Fatalf("paused goal and %s: goal %s state %s held %v", conversation, goal, state, held)
		}
	}
	if _, _, held := hold("other-conversation"); held {
		t.Fatal("a conversation that is no goal's work was held")
	}
	if got := seam.GoalChildHeldMessage(seam.GoalPaused); got != "Held: the goal that started this is paused. It picks up when the goal is resumed." {
		t.Fatalf("held message %q", got)
	}
	if reply, err := f.capture(woken("op-operator", "helper", "child-conversation")); err != nil || reply.Selected || reply.Reason != "child_goal_not_active" || len(reply.UnallocatedGoalIDs) != 0 {
		t.Fatalf("operator turn under a paused goal: %v %+v", err, reply)
	}

	f.apply("resume", seam.GoalResume)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resume did not release the held conversations")
	}
	mu.Lock()
	got := append([]seam.OpaqueID(nil), released[f.goal.GoalID]...)
	mu.Unlock()
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	if fmt.Sprint(got) != "[child-conversation grandchild-conversation worker-conversation]" {
		t.Fatalf("released %v", got)
	}
	if _, _, held := hold("child-conversation"); held {
		t.Fatal("a resumed goal still holds its child's woken work")
	}
	f.selected(woken("op-after-resume", "helper", "child-conversation"))

	// Out of budget holds the same way.
	f.request(f.child, 2000000)
	page := f.view()
	at := time.Now().UTC()
	if _, err := f.r.EvaluateGoalBoundary(f.ctx, seam.GoalContinuationObservation{GoalID: f.goal.GoalID, BoundaryOperationID: "op-lead",
		ObservedAt: at, Budgets: f.r.budgetObservations(f.ctx, page, at)}); err != nil {
		t.Fatal(err)
	}
	if state := f.view().State; state != seam.GoalBudgetExhausted {
		t.Fatalf("over the limit: state %s", state)
	}
	if _, state, held := hold("child-conversation"); !held || state != seam.GoalBudgetExhausted {
		t.Fatalf("goal out of budget: state %s held %v", state, held)
	}
	if got := seam.GoalChildHeldMessage(seam.GoalBudgetExhausted); got != "Held: the goal that started this is out of budget. It picks up when the goal has budget again." {
		t.Fatalf("held message %q", got)
	}
}

// Stopping a goal lets the woken work it held go as its own named step, with
// the stop's receipt: the work runs outside the stopped goal's budget, and its
// conversations are told why. Saving the goal stopped does not do it.
func TestStoppedGoalReleasesHeldWorkAsItsOwnStep(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	got := make(chan seam.GoalChildRelease, 4)
	f.r.OnGoalChildConversationsReleased(func(release seam.GoalChildRelease) { got <- release })
	f.apply("pause", seam.GoalPause)
	if _, _, held, err := f.r.HoldGoalChildConversation(f.ctx, "child-conversation"); err != nil || !held {
		t.Fatalf("paused goal did not hold its child: %v %v", held, err)
	}
	receipt, err := f.r.ApplyGoal(f.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop", Action: seam.GoalStop,
		GoalID: f.goal.GoalID, GoalRevision: f.view().Revision}, f.operator)
	if err != nil {
		t.Fatal(err)
	}
	var release seam.GoalChildRelease
	select {
	case release = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("stopping the goal did not release its held conversations")
	}
	if !release.Ended || release.State != seam.GoalStopped || release.GoalID != f.goal.GoalID || release.ReceiptID == "" ||
		release.ReceiptID != receipt.ReceiptID || fmt.Sprint(release.Conversations) != "[child-conversation]" {
		t.Fatalf("stop released as %+v (stop receipt %s)", release, receipt.ReceiptID)
	}
	if want := "Released: the goal that started this was stopped. The waiting work runs now and does not count toward that goal."; seam.GoalChildReleasedMessage(seam.GoalStopped) != want {
		t.Fatalf("released message %q", seam.GoalChildReleasedMessage(seam.GoalStopped))
	}
	if _, _, held, err := f.r.HoldGoalChildConversation(f.ctx, "child-conversation"); err != nil || held {
		t.Fatalf("a stopped goal still holds its child: %v %v", held, err)
	}
	select {
	case again := <-got:
		t.Fatalf("released twice: %+v", again)
	case <-time.After(200 * time.Millisecond):
	}
}

// A conversation two goals' work ran in cannot be given to either goal: its
// usage is unallocated on both, and their coverage reads partial, never complete.
func TestAmbiguousChildConversationIsUnallocated(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	other := seam.ConversationCoordinate{ConversationID: "other-goal-conversation", StandingAgentID: "other-lead", HeadID: "h2"}
	spec := seam.GoalSpec{Objective: "another goal", Target: seam.GoalTarget{StandingAgentID: "other-lead", Original: other}}
	second, err := f.r.ApplyGoal(f.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-2", Action: seam.GoalCreate, Spec: &spec}, f.operator)
	if err != nil {
		t.Fatal(err)
	}
	lead2, err := f.capture(seam.GoalExecutionCapture{OperationID: "op-lead-2", StandingAgentID: "other-lead", ConversationID: "other-goal-conversation", WorkRole: "primary"})
	if err != nil || !lead2.Selected || lead2.Snapshot.GoalID != second.GoalID {
		t.Fatalf("second goal's turn: %v %+v", err, lead2)
	}
	if _, found, err := f.r.LinkGoalChildOriginToParentOperation(f.ctx, "op-lead-2", "origin-other-child"); err != nil || !found {
		t.Fatalf("link: %v", err)
	}
	if err = f.r.ActivateGoalChild(f.ctx, lead2.Snapshot, "origin-other-child", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if reply, err := f.capture(seam.GoalExecutionCapture{OperationID: "op-other-child", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-lead-2", InheritedWorkOriginID: "origin-other-child"}); err != nil || !reply.Selected {
		t.Fatalf("second goal's child in the same conversation: %v %+v", err, reply)
	}

	reply, err := f.capture(woken("op-woken", "helper", "child-conversation"))
	if err != nil || reply.Selected || reply.Reason != "child_conversation_ambiguous" {
		t.Fatalf("woken turn in a conversation of two goals: %v %+v", err, reply)
	}
	ids := append([]seam.OpaqueID(nil), reply.UnallocatedGoalIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	want := []seam.OpaqueID{f.goal.GoalID, second.GoalID}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("unallocated goals %v, want %v", ids, want)
	}
	for _, goal := range ids {
		if err := f.r.RecordUnallocatedUsageAttempt(f.ctx, goal, "attempt-woken", reply.Reason); err != nil {
			t.Fatal(err)
		}
		// Recording it again changes nothing.
		if err := f.r.RecordUnallocatedUsageAttempt(f.ctx, goal, "attempt-woken", reply.Reason); err != nil {
			t.Fatal(err)
		}
	}
	f.usage.views["attempt-woken"] = counted("attempt-woken", 0, 0, 500, 0)
	view := f.view()
	if fmt.Sprint(view.UnallocatedUsageAttemptIDs) != "[attempt-woken]" {
		t.Fatalf("unallocated attempts %v", view.UnallocatedUsageAttemptIDs)
	}
	if o := f.tokens("ambiguous"); o.Coverage != "partial" {
		t.Fatalf("coverage %s with an unallocated request, want partial", o.Coverage)
	}
}
