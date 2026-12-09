package message

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
