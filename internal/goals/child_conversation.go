package goals

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal's child conversations are where its delegated work runs: a spawned
// child's, a Jobs worker's, a grandchild's. The goal records each one on the
// child's record the first time delegated work runs there. A turn started
// there later, by a wake (a child result, review feedback, a Jobs result, an
// agent message) or by the operator, carries no parent operation; it is still
// the goal's delegated work and counts against its budgets (Jeff, 2026-12-07:
// a subagent's spending counts against its parent goal's budget). While the
// goal is paused or out of budget, its child conversations' woken work waits
// for it (seam.GoalChildWorkHeld).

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
func (s *Store) RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt seam.OpaqueID, reason string) error {
	if goalID == "" || attempt == "" || reason == "" {
		return fmt.Errorf("goals: exact goal, attempt, and reason required")
	}
	return s.mutate(goalID, func(g *goal) error {
		for _, u := range g.body.Unallocated {
			if u.AttemptID == attempt {
				return nil
			}
		}
		g.body.Unallocated = append(g.body.Unallocated, unallocatedRecord{AttemptID: attempt, Reason: reason, ObservedAt: time.Now().UTC()})
		g.trigger = "usage_unallocated"
		return nil
	})
}

type childConversationHolds struct {
	mu      sync.Mutex
	held    map[seam.OpaqueID]map[seam.OpaqueID]struct{} // goal -> held child conversations
	release []func(goalID seam.OpaqueID, conversations []seam.OpaqueID)
}

// OnGoalChildConversationsReleased adds what is called with the conversations
// a goal held, once the goal can run again. Each message authority adds itself
// and starts the conversations it serves.
func (s *Store) OnGoalChildConversationsReleased(release func(goalID seam.OpaqueID, conversations []seam.OpaqueID)) {
	if release == nil {
		return
	}
	s.childHolds.mu.Lock()
	s.childHolds.release = append(s.childHolds.release, release)
	s.childHolds.mu.Unlock()
}

// HoldGoalChildConversation reports whether woken work queued in the
// conversation waits for its goal. It reads the goal under the goal's lock,
// which every change of the goal's state saves under, so a hold taken here is
// always released by the save that lets the goal run again.
func (s *Store) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if conversation == "" {
		return "", "", false, fmt.Errorf("goals: exact conversation required")
	}
	owners, err := s.childConversationOwners(conversation)
	if err != nil || len(owners) == 0 {
		return "", "", false, err
	}
	goalID := owners[len(owners)-1].goal
	for _, o := range owners {
		if o.goal != goalID {
			// Two goals' work: neither can hold it; its usage is unallocated on both.
			return "", "", false, nil
		}
	}
	defer s.lockGoal(goalID, "hold_child_conversation")()
	g, err := s.load(goalID)
	if err != nil {
		if isMissingGoal(err) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	state := g.body.State
	if !seam.GoalChildWorkHeld(state) {
		return goalID, state, false, nil
	}
	s.childHolds.mu.Lock()
	if s.childHolds.held == nil {
		s.childHolds.held = map[seam.OpaqueID]map[seam.OpaqueID]struct{}{}
	}
	if s.childHolds.held[goalID] == nil {
		s.childHolds.held[goalID] = map[seam.OpaqueID]struct{}{}
	}
	_, already := s.childHolds.held[goalID][conversation]
	s.childHolds.held[goalID][conversation] = struct{}{}
	s.childHolds.mu.Unlock()
	if !already {
		s.logEvent("goal holds its child conversation's woken work", "receipt", true, "goal_id", goalID, "goal_state", state, "conversation_id", conversation,
			"effect", "queued woken work there waits until the goal can run again")
	}
	return goalID, state, true, nil
}

// releaseChildConversations hands back the conversations a goal held once a
// save leaves it able to run. The caller holds the goal's lock; the release
// runs off it.
func (s *Store) releaseChildConversations(g *goal) {
	if seam.GoalChildWorkHeld(g.body.State) {
		return
	}
	goalID := g.id()
	s.childHolds.mu.Lock()
	held := s.childHolds.held[goalID]
	delete(s.childHolds.held, goalID)
	release := slices.Clone(s.childHolds.release)
	s.childHolds.mu.Unlock()
	if len(held) == 0 {
		return
	}
	conversations := make([]seam.OpaqueID, 0, len(held))
	for c := range held {
		conversations = append(conversations, c)
	}
	slices.Sort(conversations)
	s.logEvent("goal released its child conversations' woken work", "receipt", true, "goal_id", goalID, "goal_state", g.body.State,
		"conversations", len(conversations))
	if len(release) == 0 {
		s.logWarn("goal child conversations released with no one to start them", "goal_id", goalID, "conversations", len(conversations),
			"effect", "their queued woken work starts with the next input there or the next restart")
		return
	}
	for _, r := range release {
		go r(goalID, conversations)
	}
}
