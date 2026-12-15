package goals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal's child conversations are the conversations its delegated work runs
// in: a spawned child agent's, a Jobs worker's, and theirs in turn. The first
// delegated turn there records the conversation on its child record. A turn
// that starts there later (woken by an agent message, a Jobs result or review
// feedback, or typed by the person) is that goal's delegated work while the
// goal runs. While the goal is paused, out of budget or stopped, automatic
// work queued there waits (GoalChildConversationHold); the person's own input
// runs and is not counted.

func addGoalID(ids []seam.OpaqueID, id seam.OpaqueID) []seam.OpaqueID {
	if slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}

// childConversationGoals names the goals whose children ran in the
// conversation. It reads the attribution index only, never the goal files.
func (s *Store) childConversationGoals(conversation seam.OpaqueID) ([]seam.OpaqueID, error) {
	if err := s.ensureAttributionIndex(); err != nil {
		return nil, err
	}
	s.attr.mu.Lock()
	defer s.attr.mu.Unlock()
	return slices.Clone(s.attr.conv[conversation]), nil
}

func (s *Store) indexChildConversation(conversation, goalID seam.OpaqueID) {
	s.attr.mu.Lock()
	if s.attr.conv != nil {
		s.attr.conv[conversation] = addGoalID(s.attr.conv[conversation], goalID)
	}
	s.attr.mu.Unlock()
}

// noteChildConversation records, after a delegated capture, the conversation
// the child's work runs in. The goal file is written once per goal and
// conversation. A failed write leaves the capture as it was and is logged:
// this process still knows the conversation, a restart does not.
func (s *Store) noteChildConversation(reply seam.GoalExecutionCaptureReply, err error) (seam.GoalExecutionCaptureReply, error) {
	snap := reply.Snapshot
	if err != nil || !reply.Selected || snap.WorkRole != "delegated" || snap.WorkOriginID == "" || snap.ConversationID == "" {
		return reply, err
	}
	if known, indexErr := s.childConversationGoals(snap.ConversationID); indexErr != nil || slices.Contains(known, snap.GoalID) {
		return reply, err
	}
	own := false
	writeErr := s.mutate(snap.GoalID, func(g *goal) error {
		if snap.ConversationID == g.body.Original.ConversationID || slices.Contains(g.body.MovedFrom, snap.ConversationID) {
			own = true
			return errNothingToSave
		}
		idx := -1
		for i, c := range g.body.Children {
			if slices.Contains(c.ConversationIDs, snap.ConversationID) {
				return errNothingToSave
			}
			if c.WorkOriginID == snap.WorkOriginID {
				idx = i
			}
		}
		if idx < 0 {
			return fmt.Errorf("goals: child work origin %s is not linked to goal %s", snap.WorkOriginID, snap.GoalID)
		}
		c := &g.body.Children[idx]
		c.ConversationIDs = append(c.ConversationIDs, snap.ConversationID)
		g.trigger = "child_conversation"
		return nil
	})
	if own {
		return reply, err
	}
	s.indexChildConversation(snap.ConversationID, snap.GoalID)
	attrs := []any{"receipt", true, "goal_id", snap.GoalID, "work_origin_id", snap.WorkOriginID, "conversation_id", snap.ConversationID, "operation_id", snap.OperationID}
	if writeErr != nil && !errors.Is(writeErr, errNothingToSave) {
		s.logWarn("goal child conversation not saved", append(attrs, "cause", writeErr.Error(),
			"effect", "this process counts and holds later turns there; after a restart they are not the goal's")...)
		return reply, err
	}
	s.logEvent("goal child conversation linked", attrs...)
	return reply, err
}

// captureChildConversation selects the goal whose child conversation this is,
// for a turn that is not itself delegated by a parent operation. handled is
// false when the conversation is no goal's child conversation. The caller
// holds the operation's lock (CaptureGoalExecution).
func (s *Store) captureChildConversation(request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, bool, error) {
	goalIDs, err := s.childConversationGoals(request.ConversationID)
	if err != nil || len(goalIDs) == 0 {
		return seam.GoalExecutionCaptureReply{}, err != nil, err
	}
	notCounted := func(reason string, attrs ...any) (seam.GoalExecutionCaptureReply, bool, error) {
		s.recordSelection(request, reason)
		s.logEvent("goal execution selection observed", append([]any{"receipt", true, "operation_id", request.OperationID, "outcome", reason,
			"conversation_id", request.ConversationID, "goal_ids", goalIDs, "effect", "the turn runs; its usage is not counted against the goal"}, attrs...)...)
		return seam.GoalExecutionCaptureReply{Reason: reason}, true, nil
	}
	if len(goalIDs) > 1 {
		return notCounted("child_conversation_ambiguous")
	}
	g, err := s.load(goalIDs[0])
	if isMissingGoal(err) {
		return seam.GoalExecutionCaptureReply{}, false, nil
	}
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, true, err
	}
	if state := g.body.State; (state != seam.GoalActive && state != seam.GoalBlocked) || s.goalStopping(g.id()) {
		return notCounted("child_goal_not_active", "goal_state", state)
	}
	idx := -1
	for i, c := range g.body.Children {
		if slices.Contains(c.ConversationIDs, request.ConversationID) {
			idx = i // the newest child that ran here decides
		}
	}
	if idx < 0 {
		return notCounted("child_conversation_unattributable")
	}
	c := g.body.Children[idx]
	record, ok := g.specAt(c.GoalRevision)
	if !ok {
		return notCounted("child_conversation_unattributable", "goal_revision", c.GoalRevision)
	}
	snapshot := seam.GoalExecutionSnapshot{OperationID: request.OperationID, GoalID: g.id(), GoalRevision: c.GoalRevision, PrincipalID: request.PrincipalID,
		StandingAgentID: g.body.StandingAgentID, ConversationID: request.ConversationID, WorkRole: "delegated",
		ParentOperationID: c.ParentOperationID, WorkOriginID: c.WorkOriginID, Spec: record.Spec, CapturedAt: time.Now().UTC()}
	resolveSnapshotAuthority(g, &snapshot)
	s.ops.putSnapshot(snapshot)
	s.logEvent("goal execution snapshot captured", "receipt", true, "operation_id", snapshot.OperationID, "goal_id", snapshot.GoalID,
		"goal_revision", snapshot.GoalRevision, "work_role", snapshot.WorkRole, "work_origin_id", snapshot.WorkOriginID,
		"conversation_id", request.ConversationID, "cause", "goal_child_conversation")
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, true, nil
}

// GoalChildConversationHold reports whether automatic work queued in the
// conversation waits for the goal whose child ran there: a paused goal, one
// out of budget, and a stopped one hold it. goalID and state name the goal
// that decided. A conversation no goal's child ran in is not held. err from
// the index leaves the work unheld; err reading a known goal holds it.
func (s *Store) GoalChildConversationHold(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	goalIDs, err := s.childConversationGoals(conversation)
	if err != nil {
		return "", "", false, err
	}
	var lastID seam.OpaqueID
	var last seam.GoalState
	for _, id := range goalIDs {
		state, err := s.currentGoalState(id)
		if isMissingGoal(err) {
			continue
		}
		if err != nil {
			return id, "", true, err
		}
		if s.goalStopping(id) {
			state = seam.GoalStopped
		}
		if state == seam.GoalPaused || state == seam.GoalBudgetExhausted || state == seam.GoalStopped {
			return id, state, true, nil
		}
		lastID, last = id, state
	}
	return lastID, last, false, nil
}

// currentGoalState reads a goal's state from the in-memory goal cache when it
// holds the goal, else from the goal file.
func (s *Store) currentGoalState(id seam.OpaqueID) (seam.GoalState, error) {
	s.cache.mu.Lock()
	job, cached := s.cache.jobs[string(id)]
	s.cache.mu.Unlock()
	if cached {
		var body struct {
			State seam.GoalState `json:"state"`
		}
		if json.Unmarshal(job.Body, &body) == nil && body.State != "" {
			return body.State, nil
		}
	}
	g, err := s.load(id)
	if err != nil {
		return "", err
	}
	return g.body.State, nil
}
