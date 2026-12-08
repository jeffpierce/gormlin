package goals

import (
	"context"
	"fmt"
	"slices"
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
		delete(s.attr.unlinkedChildren, owner.origin)
	}
	s.attr.mu.Unlock()
}

// recordChildConversation records that the child's delegated work runs in the
// conversation. The saved assignment supplies the link again on the next
// wake if writing it fails here.
func (s *Store) recordChildConversation(goalID, origin, conversation seam.OpaqueID, source string) error {
	if goalID == "" || origin == "" || conversation == "" {
		return nil
	}
	owner := convOwner{goal: goalID, origin: origin}
	if owners, err := s.childConversationOwners(conversation); err == nil && slices.Contains(owners, owner) {
		return nil
	}
	var recorded bool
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
		recorded = true
		return nil
	})
	if err != nil {
		s.attr.mu.Lock()
		if s.attr.unlinkedChildren != nil {
			s.attr.unlinkedChildren[origin] = goalID
		}
		s.attr.mu.Unlock()
		s.logWarn("goal child conversation not recorded", "goal_id", goalID, "origin", origin, "conversation_id", conversation, "cause", err.Error(),
			"source", source, "effect", "the saved child assignment will be checked again on wake")
		return err
	}
	s.noteChildConversation(conversation, owner)
	if recorded {
		s.logEvent("goal child conversation linked", "receipt", true, "goal_id", goalID, "origin", origin, "conversation_id", conversation, "source", source)
	}
	return nil
}

// RecoverGoalChildConversations joins durable assignments to existing exact
// goal child origins. A failed write leaves the assignment available to retry.
func (s *Store) RecoverGoalChildConversations(conversation seam.OpaqueID, admissions []seam.ChildAdmission) ([]seam.ChildAdmission, error) {
	if len(admissions) == 0 {
		return nil, nil
	}
	if err := s.ensureAttributionIndex(); err != nil {
		return nil, err
	}
	var unmatched []seam.ChildAdmission
	for _, ad := range admissions {
		if goalID, found := s.originOwnerOf(ad.WorkOriginID); found {
			if err := s.recordChildConversation(goalID, ad.WorkOriginID, conversation, "saved_child_assignment"); err != nil {
				return nil, err
			}
		} else if ad.Upstream != nil && ad.Upstream.RunID != "" {
			unmatched = append(unmatched, ad)
		}
	}
	return unmatched, nil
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
		s.logWarn("goal child conversation snapshot unreadable", "receipt", true, "goal_id", goalIDs[0], "operation_id", request.OperationID,
			"conversation_id", request.ConversationID, "cause", err.Error())
		return s.unattributableChildConversation(request, "child_goal_read_failed", goalIDs), true, nil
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
	rec := s.recordSelection(request, reason)
	rec.UnallocatedGoalIDs = slices.Clone(goalIDs)
	s.ops.putSelection(request.OperationID, rec)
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
