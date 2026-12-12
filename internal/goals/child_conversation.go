package goals

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The first delegated turn records its conversation on the goal's child.
// Later turns there count against that goal without a parent operation.
// Pause and exhaustion hold automatic work. Stop retains it in the inbox.
type convOwner struct {
	goal, origin seam.OpaqueID
}

func addConvOwner(owners []convOwner, owner convOwner) []convOwner {
	if slices.Contains(owners, owner) {
		return owners
	}
	return append(owners, owner)
}

func (s *Store) childConversationOwners(conversation seam.OpaqueID) ([]convOwner, error) {
	if err := s.ensureAttributionIndex(); err != nil {
		return nil, err
	}
	s.attr.mu.Lock()
	defer s.attr.mu.Unlock()
	return slices.Clone(s.attr.conv[conversation]), nil
}

func (s *Store) noteChildConversation(conversation seam.OpaqueID, owner convOwner) {
	s.attr.mu.Lock()
	if s.attr.conv != nil {
		s.attr.conv[conversation] = addConvOwner(s.attr.conv[conversation], owner)
	}
	s.attr.mu.Unlock()
}

// recordChildConversation records that the child's delegated work runs in the
// conversation. A failed write leaves this turn attributed (its snapshot is
// already captured); only later woken turns there would not be found, so it is
// logged as about to break.
func (s *Store) recordChildConversation(goalID, origin, conversation seam.OpaqueID) {
	if goalID == "" || origin == "" || conversation == "" {
		return
	}
	owner := convOwner{goal: goalID, origin: origin}
	if owners, err := s.childConversationOwners(conversation); err == nil && slices.Contains(owners, owner) {
		return
	}
	err := s.mutate(goalID, func(g *goal) error {
		_, idx := findChild([]*goal{g}, origin)
		if idx < 0 {
			return fmt.Errorf("goals: child work origin %s is not linked to goal %s", origin, goalID)
		}
		c := &g.body.Children[idx]
		if slices.Contains(c.ConversationIDs, conversation) {
			return nil
		}
		c.ConversationIDs = append(c.ConversationIDs, conversation)
		g.trigger = "child_conversation"
		return nil
	})
	if err != nil {
		s.logWarn("goal child conversation not recorded", "goal_id", goalID, "origin", origin, "conversation_id", conversation, "cause", err.Error(),
			"effect", "this turn counts against the goal; a turn woken later in this conversation is not found as the goal's work")
		return
	}
	s.noteChildConversation(conversation, owner)
}

// captureChildConversation selects the goal whose child conversation this is,
// for a turn that is not itself delegated from a parent operation. handled is
// false when the conversation is no goal's child conversation. The caller holds
// the operation's lock (CaptureGoalExecution).
func (s *Store) captureChildConversation(request seam.GoalExecutionCapture) (reply seam.GoalExecutionCaptureReply, handled bool, err error) {
	owners, err := s.childConversationOwners(request.ConversationID)
	if err != nil || len(owners) == 0 {
		return reply, err != nil, err
	}
	var goalIDs []seam.OpaqueID
	for _, o := range owners {
		if !slices.Contains(goalIDs, o.goal) {
			goalIDs = append(goalIDs, o.goal)
		}
	}
	if len(goalIDs) > 1 {
		return s.unattributableChildConversation(request, "child_conversation_ambiguous", goalIDs), true, nil
	}
	g, err := s.load(goalIDs[0])
	if err != nil {
		if isMissingGoal(err) {
			// The goal was deleted; its child conversations are no one's work.
			return reply, false, nil
		}
		return reply, true, err
	}
	state := g.body.State
	if (state != seam.GoalActive && state != seam.GoalBlocked) || s.goalStopping(g.id()) {
		// As in the goal's own conversation, a turn the goal is not running is not the goal's.
		const reason = "child_goal_not_active"
		s.recordSelection(request, reason)
		s.logEvent("goal execution selection observed", "operation_id", request.OperationID, "outcome", reason, "goal_id", g.id(), "goal_state", state,
			"conversation_id", request.ConversationID)
		return seam.GoalExecutionCaptureReply{Reason: reason}, true, nil
	}
	// The newest record of this conversation decides which child's work it is.
	owner := owners[len(owners)-1]
	_, idx := findChild([]*goal{g}, owner.origin)
	if idx < 0 {
		return s.unattributableChildConversation(request, "child_conversation_unattributable", goalIDs), true, nil
	}
	c := g.body.Children[idx]
	record, ok := g.specAt(c.GoalRevision)
	if !ok {
		return s.unattributableChildConversation(request, "child_conversation_unattributable", goalIDs), true, nil
	}
	snapshot := seam.GoalExecutionSnapshot{OperationID: request.OperationID, GoalID: g.id(), GoalRevision: c.GoalRevision, PrincipalID: request.PrincipalID,
		StandingAgentID: g.body.StandingAgentID, ConversationID: request.ConversationID, WorkRole: "delegated",
		ParentOperationID: c.ParentOperationID, WorkOriginID: c.WorkOriginID, Spec: record.Spec, CapturedAt: time.Now().UTC()}
	resolveSnapshotAuthority(g, &snapshot)
	s.ops.putSnapshot(snapshot)
	s.logEvent("goal execution snapshot captured", "operation_id", snapshot.OperationID, "goal_id", snapshot.GoalID, "goal_revision", snapshot.GoalRevision,
		"work_role", snapshot.WorkRole, "work_origin_id", snapshot.WorkOriginID, "conversation_id", request.ConversationID, "cause", "goal_child_conversation")
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, true, nil
}

// unattributableChildConversation is a turn that is a goal's child work but
// cannot be counted in one goal's budgets: each goal named records its usage
// as unallocated, so its coverage reads partial.
func (s *Store) unattributableChildConversation(request seam.GoalExecutionCapture, reason string, goalIDs []seam.OpaqueID) seam.GoalExecutionCaptureReply {
	s.recordSelection(request, reason)
	s.logWarn("goal child conversation usage unallocated", "operation_id", request.OperationID, "conversation_id", request.ConversationID,
		"goal_ids", goalIDs, "cause", reason, "effect", "the turn runs; its usage is unallocated on these goals and their budgets read partial coverage")
	return seam.GoalExecutionCaptureReply{Reason: reason, UnallocatedGoalIDs: goalIDs}
}

// RecordUnallocatedUsageAttempt records a usage attempt that is the goal's
// work but is not counted in its budgets. Recording it again is not a change.
// It returns once the row is written, and a write that fails returns its own
// cause: the mark must outlive a crash, so the caller keeps the request unsent
// rather than send it with no written trace on the goal.
func (s *Store) RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt seam.OpaqueID, reason string) error {
	if goalID == "" || attempt == "" || reason == "" {
		return fmt.Errorf("goals: exact goal, attempt, and reason required")
	}
	rec := unallocatedRecord{AttemptID: attempt, Reason: reason, ObservedAt: time.Now().UTC()}
	return s.mutate(goalID, func(g *goal) error {
		for _, u := range g.body.Unallocated {
			if u.AttemptID == attempt {
				return nil
			}
		}
		g.body.Unallocated = append(g.body.Unallocated, rec)
		g.trigger = "usage_unallocated"
		return nil
	})
}

type childConversationHolds struct {
	mu      sync.Mutex
	held    map[seam.OpaqueID]map[seam.OpaqueID]struct{} // goal -> held child conversations
	release []func(seam.GoalChildRelease)
}

// OnGoalChildConversationsReleased adds what is called with the conversations
// a goal held, once the goal lets their work go. Each message authority adds
// itself and starts the conversations it serves.
func (s *Store) OnGoalChildConversationsReleased(release func(seam.GoalChildRelease)) {
	if release == nil {
		return
	}
	s.childHolds.mu.Lock()
	s.childHolds.release = append(s.childHolds.release, release)
	s.childHolds.mu.Unlock()
}

// HoldGoalChildConversation checks each owner. Its hold registration and the
// goal state transition use the same lock so a transition can wake the inbox.
func (s *Store) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if conversation == "" {
		return "", "", false, fmt.Errorf("goals: exact conversation required")
	}
	owners, err := s.childConversationOwners(conversation)
	if err != nil || len(owners) == 0 {
		return "", "", false, err
	}
	var openGoal seam.OpaqueID
	var openState seam.GoalState
	for _, owner := range owners {
		id, state, held, err := s.holdGoalChildConversation(owner.goal, conversation)
		if held || err != nil {
			return id, state, held, err
		}
		openGoal, openState = id, state
	}
	return openGoal, openState, false, nil
}

func (s *Store) holdGoalChildConversation(goalID, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	defer s.lockGoal(goalID, "hold_child_conversation")()
	g, err := s.load(goalID)
	if err != nil {
		if isMissingGoal(err) {
			return "", "", false, nil
		}
		s.rememberHeldChildConversation(goalID, conversation)
		return goalID, "", true, err
	}
	state := g.body.State
	switch state {
	case seam.GoalActive, seam.GoalBlocked, seam.GoalPaused, seam.GoalBudgetExhausted, seam.GoalCompleted:
	case seam.GoalStopped:
		return goalID, state, true, nil
	default:
		s.rememberHeldChildConversation(goalID, conversation)
		return goalID, "", true, fmt.Errorf("goals: unknown goal state %q", state)
	}
	if s.goalStopping(goalID) {
		s.rememberHeldChildConversation(goalID, conversation)
		return goalID, "", true, fmt.Errorf("goals: stop is in progress")
	}
	if !seam.GoalChildWorkHeld(state) {
		return goalID, state, false, nil
	}
	s.rememberHeldChildConversation(goalID, conversation)
	return goalID, state, true, nil
}

func (s *Store) rememberHeldChildConversation(goalID, conversation seam.OpaqueID) {
	s.childHolds.mu.Lock()
	defer s.childHolds.mu.Unlock()
	if s.childHolds.held == nil {
		s.childHolds.held = map[seam.OpaqueID]map[seam.OpaqueID]struct{}{}
	}
	if s.childHolds.held[goalID] == nil {
		s.childHolds.held[goalID] = map[seam.OpaqueID]struct{}{}
	}
	s.childHolds.held[goalID][conversation] = struct{}{}
}

// releaseResumedChildConversations hands back the conversations a goal held
// once a save leaves it able to run again: their work counts against it as
// before. An ended goal's notification is its own step,
// never a side effect of saving it. The caller holds the goal's lock; the
// release runs off it.
func (s *Store) releaseResumedChildConversations(g *goal) {
	if seam.GoalChildWorkHeld(g.body.State) || seam.GoalEnded(g.body.State) || s.goalStopping(g.id()) {
		return
	}
	conversations, release := s.takeHeldChildConversations(g.id())
	if len(conversations) == 0 {
		return
	}
	s.logEvent("goal released its child conversations' woken work", "receipt", true, "goal_id", g.id(), "goal_state", g.body.State,
		"conversations", len(conversations), "effect", "the queued work starts and counts against the goal")
	s.handBackChildConversations(release, seam.GoalChildRelease{GoalID: g.id(), State: g.body.State, Conversations: conversations})
}

// recheckEndedGoalChildWork asks child inboxes to report the saved terminal
// state. The inbox rechecks it before any claim, even after a restart.
func (s *Store) recheckEndedGoalChildWork(goalID seam.OpaqueID, receipt seam.GoalReceipt) {
	conversations, release := s.takeHeldChildConversations(goalID)
	if len(conversations) == 0 {
		return
	}
	s.handBackChildConversations(release, seam.GoalChildRelease{GoalID: goalID, State: receipt.State,
		Ended: seam.GoalEndedReleasesHeldWork(receipt.State), ReceiptID: receipt.ReceiptID, Conversations: conversations})
}

func (s *Store) takeHeldChildConversations(goalID seam.OpaqueID) ([]seam.OpaqueID, []func(seam.GoalChildRelease)) {
	s.childHolds.mu.Lock()
	held := s.childHolds.held[goalID]
	delete(s.childHolds.held, goalID)
	release := slices.Clone(s.childHolds.release)
	s.childHolds.mu.Unlock()
	conversations := make([]seam.OpaqueID, 0, len(held))
	for c := range held {
		conversations = append(conversations, c)
	}
	slices.Sort(conversations)
	return conversations, release
}

func (s *Store) handBackChildConversations(release []func(seam.GoalChildRelease), r seam.GoalChildRelease) {
	if len(release) == 0 {
		s.logWarn("goal child conversations have no inbox listener", "goal_id", r.GoalID, "goal_state", r.State, "conversations", len(r.Conversations),
			"effect", "the next inbox activation checks the saved goal state")
		return
	}
	for _, start := range release {
		go start(r)
	}
}
