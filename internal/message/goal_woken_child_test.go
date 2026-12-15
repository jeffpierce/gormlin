package message

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn woken later in a goal's subagent conversation (an agent message, a
// Jobs result, review feedback) is the subagent spending, so it counts against
// the goal as delegated usage. Every turn goes through request admission with
// a stub provider; the goal's counts are read from its accounting.
func TestWokenChildTurnsCountAsDelegatedGoalUsage(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	child := r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.spawn(child, "origin-grandchild")
	r.work("grandchild-conversation", "helper", goalAdmissionChild(child, "origin-grandchild"))
	r.expect("the goal, a child, a Jobs worker and a grandchild", 4, 4400)

	r.report(2000, 200)
	r.wake("child-conversation", "helper", seam.InboxOriginAgent)
	r.expect("an agent message woke the child", 5, 6600)
	r.report(3000, 300)
	r.wake("worker-conversation", "lead", seam.InboxOriginJob)
	r.expect("a Jobs result woke the worker", 6, 9900)
	r.report(4000, 400)
	coord, _ := queueFrom(r, "grandchild-conversation", "helper", seam.InboxOriginOperator, seam.InboxSourceReviewFeedback)
	r.a.startInboxTurn(coord)
	waitTurn(r, "review feedback in the grandchild")
	r.expect("review feedback woke the grandchild", 7, 14300)
	if got := roleTokens(r, "delegated"); got != 14300-1100 {
		t.Fatalf("delegated tokens %d, want every child turn (%d)", got, 14300-1100)
	}

	other := r.wake("other-conversation", "lead", seam.InboxOriginAgent)
	r.expect("an unrelated conversation", 7, 14300)
	if attempts := r.usage.attempts(other); len(attempts) != 1 {
		t.Fatalf("the unrelated turn made %d requests, want 1", len(attempts))
	}
}

// A paused or out-of-budget goal holds the automatic work queued in its
// subagents' conversations: it stays queued, the conversation says why once,
// and nothing reaches the provider. The person's own message and their
// dag_hold answer run at once and alone. Resume starts the held work, which
// counts.
func TestPausedGoalHoldsWokenChildWork(t *testing.T) {
	r := newGoalAdmissionRig(t, []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "100000", Unit: "tokens"}})
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.work("worker-conversation", "lead", r.jobsWorker(lead, "run1", "origin-worker"))
	r.expect("before the pause", 3, 3300)
	calls := r.adapter.callCount()

	r.apply("pause", seam.GoalPause)
	coord, agentItem := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	_, feedback := queueFrom(r, "child-conversation", "helper", seam.InboxOriginOperator, seam.InboxSourceReviewFeedback)
	r.a.startInboxTurn(coord)
	r.noTurn("child-conversation")
	if got := r.adapter.callCount(); got != calls || r.store.pending("child-conversation") != 2 || len(finishedItems(r)) != 0 {
		t.Fatalf("paused goal's child: %d requests, %d queued, finished %v; want none sent, 2 queued", got-calls, r.store.pending("child-conversation"), finishedItems(r))
	}
	notices, _ := r.store.ListConversationNotices(r.ctx, coord)
	if len(notices) != 1 || notices[0].Message != "Held: the goal that started this is paused. It picks up when the goal is resumed." || notices[0].Code != string(seam.CodeGoalNotActive) {
		t.Fatalf("held child notices %+v, want one plain-words hold", notices)
	}

	// The person's own message, then their dag_hold answer, each run alone and uncounted.
	for _, origin := range []seam.InboxOrigin{seam.InboxOriginOperator, seam.InboxOriginDAGHold} {
		before := len(finishedItems(r))
		_, typed := queueFrom(r, "child-conversation", "helper", origin, "")
		r.a.startInboxTurn(coord)
		waitTurn(r, string(origin)+" input in a held conversation")
		if got := finishedItems(r)[before:]; !slices.Equal(got, []seam.OpaqueID{typed}) {
			t.Fatalf("%s turn delivered %v, want only %s", origin, got, typed)
		}
		if left := r.store.pending("child-conversation"); left != 2 {
			t.Fatalf("%s turn took held work: %d queued, want 2", origin, left)
		}
	}
	r.a.activeWG.Wait()
	r.noTurn("child-conversation")
	r.expect("the person's input while paused", 3, 3300)

	// Resume: the goal's write releases the held work, which runs and counts.
	before := len(finishedItems(r))
	r.apply("resume", seam.GoalResume)
	waitTurn(r, "the released held work")
	if got := finishedItems(r)[before:]; len(got) != 2 || !slices.Contains(got, agentItem) || !slices.Contains(got, feedback) {
		t.Fatalf("released turn delivered %v, want %s and %s", got, agentItem, feedback)
	}
	r.expect("the released turn", 4, 4400)

	// Out of budget holds the same way, in its own words.
	used := fmt.Sprint(*r.accounting().Accounting.Counters.TotalTokens + 200000)
	if _, err := r.goals.EvaluateGoalBoundary(r.ctx, seam.GoalContinuationObservation{GoalID: r.goal.GoalID, BoundaryOperationID: lead, ObservedAt: time.Now().UTC(),
		Budgets: []seam.GoalBudgetObservation{{BudgetID: "tokens", State: "exhausted", ObservedValue: &used, Unit: "tokens", Coverage: "complete", ObservedAt: time.Now().UTC(), LinkedRequests: 4}}}); err != nil {
		t.Fatal(err)
	}
	if state := r.accounting().State; state != seam.GoalBudgetExhausted {
		t.Fatalf("over the limit: goal state %s", state)
	}
	calls = r.adapter.callCount()
	worker, _ := queueFrom(r, "worker-conversation", "lead", seam.InboxOriginJob, "")
	r.a.startInboxTurn(worker)
	r.noTurn("worker-conversation")
	if got := r.adapter.callCount(); got != calls || r.store.pending("worker-conversation") != 1 {
		t.Fatalf("out-of-budget goal's worker ran: %d requests, %d queued", got-calls, r.store.pending("worker-conversation"))
	}
	notices, _ = r.store.ListConversationNotices(r.ctx, worker)
	if len(notices) != 1 || notices[0].Message != "Held: the goal that started this is out of budget. It picks up when the goal has budget again." {
		t.Fatalf("out-of-budget worker notices %+v", notices)
	}
}

// A held conversation's running turn takes only the person's own input at a
// tool round; the automatic work queued there stays held.
func TestHeldChildToolRoundTakesOnlyThePersonsInput(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.a.activeWG.Wait()
	scoped := &scopedInboxRecorder{goalAdmissionStore: r.store}
	r.a.store = scoped
	job := &dispatchJob{op: &opState{conversationID: "child-conversation", operationID: seam.NewOpaqueID()}}
	for _, step := range []seam.GoalAction{"", seam.GoalPause, seam.GoalResume} {
		if step != "" {
			r.apply(seam.OpaqueID(step), step)
		}
		if err := r.a.prepareInboxBoundary(r.ctx, job, &seam.WorkingTurnSequence{}); err != nil {
			t.Fatal(err)
		}
	}
	if want := []seam.InboxScope{seam.InboxScopeAll, seam.InboxScopeDirectOperator, seam.InboxScopeAll}; !slices.Equal(scoped.scopes(), want) {
		t.Fatalf("tool rounds asked for %q, want %q", scoped.scopes(), want)
	}
}

type scopedInboxRecorder struct {
	*goalAdmissionStore
	mu    sync.Mutex
	asked []seam.InboxScope
}

func (s *scopedInboxRecorder) PrepareInboxTurn(context.Context, seam.LiveControlTarget, uint64) (seam.InboxBatch, error) {
	s.record(seam.InboxScopeAll)
	return seam.InboxBatch{}, nil
}

func (s *scopedInboxRecorder) PrepareInboxTurnScoped(_ context.Context, _ seam.LiveControlTarget, _ uint64, scope seam.InboxScope) (seam.InboxBatch, error) {
	s.record(scope)
	return seam.InboxBatch{}, nil
}

func (s *scopedInboxRecorder) record(scope seam.InboxScope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, scope)
}

func (s *scopedInboxRecorder) scopes() []seam.InboxScope {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// queueFrom queues one item with an origin and source, as its producer does.
func queueFrom(r *goalAdmissionRig, conversation, agent seam.OpaqueID, origin seam.InboxOrigin, source string) (seam.AttachmentCoordinate, seam.OpaqueID) {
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

func waitTurn(r *goalAdmissionRig, what string) {
	r.t.Helper()
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		r.t.Fatalf("%s did not run", what)
	}
}

func roleTokens(r *goalAdmissionRig, role string) int64 {
	for _, total := range r.accounting().Accounting.RoleTotals {
		if total.WorkRole == role && total.Counters.TotalTokens != nil {
			return *total.Counters.TotalTokens
		}
	}
	return -1
}
