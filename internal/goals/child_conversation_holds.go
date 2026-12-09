package goals

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type childConversationHolds struct {
	mu      sync.Mutex
	held    map[seam.OpaqueID]map[seam.OpaqueID]struct{} // goal -> held child conversations
	release map[seam.OpaqueID]func(seam.GoalChildRelease)
}

// OnGoalChildConversationsReleased adds what is called with the conversations
// a goal held, once the goal lets their work go. Each message authority adds
// itself and starts the conversations it serves.
func (s *Store) OnGoalChildConversationsReleased(release func(seam.GoalChildRelease)) func() {
	if release == nil {
		return func() {}
	}
	id := seam.NewOpaqueID()
	s.childHolds.mu.Lock()
	if s.childHolds.release == nil {
		s.childHolds.release = map[seam.OpaqueID]func(seam.GoalChildRelease){}
	}
	s.childHolds.release[id] = release
	s.childHolds.mu.Unlock()
	return func() {
		s.childHolds.mu.Lock()
		delete(s.childHolds.release, id)
		s.childHolds.mu.Unlock()
	}
}

// HoldGoalChildConversation checks each owner. Its hold registration and the
// goal state transition use the same lock so a transition can wake the inbox.
func (s *Store) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if conversation == "" {
		return "", "", false, fmt.Errorf("goals: exact conversation required")
	}
	owners, err := s.childConversationOwners(conversation)
	if err != nil {
		return "", "", false, err
	}
	backfillErr := s.recoverRetainedChildConversations(ctx, owners)
	if len(owners) == 0 {
		// A legacy assignment read can fail before it reveals its conversation.
		// With no indexed owner, it cannot hold this unrelated conversation.
		owners, err = s.childConversationOwners(conversation)
		if err != nil || len(owners) == 0 {
			return "", "", false, err
		}
	}
	if backfillErr != nil {
		var failure childBackfillFailure
		if errors.As(backfillErr, &failure) {
			owner := convOwner{goal: failure.goal, origin: failure.origin}
			if slices.Contains(owners, owner) {
				registered, err := s.rememberFailedChildConversation(failure, conversation)
				if err != nil {
					return "", "", false, err
				}
				if registered {
					return failure.goal, "", true, backfillErr
				}
			}
			// The failed assignment belongs to a sibling origin in this goal.
			// Its retry is armed, but it must not hold this conversation.
			owners, err = s.childConversationOwners(conversation)
			if err != nil {
				return "", "", false, err
			}
			if len(owners) == 0 {
				return "", "", false, nil
			}

		} else {
			// A generic recovery error has no single assignment scope. Retry each
			// assignment that is still pending, preserving the scoped retry API.
			type pendingRetry struct {
				goal, origin seam.OpaqueID
			}
			s.attr.mu.Lock()
			pending := make([]pendingRetry, 0, len(s.attr.unlinkedChildren))
			for origin, goal := range s.attr.unlinkedChildren {
				pending = append(pending, pendingRetry{goal: goal, origin: origin})
			}
			s.attr.mu.Unlock()
			for _, retry := range pending {
				s.armChildBackfillRetry(retry.goal, retry.origin, backfillErr)
			}
			s.logWarn("goal child backfill retry armed for pending origins after unscoped recovery failure",
				"count", len(pending), "cause_type", fmt.Sprintf("%T", backfillErr), "cause", backfillErr.Error())
			return "", "", false, backfillErr
		}
	}
	var openGoal seam.OpaqueID
	var openState seam.GoalState
	for _, owner := range owners {
		id, state, held, err := s.holdGoalChildConversation(owner.goal, conversation)
		if held || err != nil {
			return id, state, held, err
		}
		if id != "" && (openGoal == "" || !seam.GoalEnded(state)) {
			openGoal, openState = id, state
		}
	}
	return openGoal, openState, false, nil
}

// rememberFailedChildConversation serializes hold registration with both the
// assignment recovery pass and goal releases. It only registers while the
// exact failing origin remains queued for backfill.
func (s *Store) rememberFailedChildConversation(failure childBackfillFailure, conversation seam.OpaqueID) (bool, error) {
	s.attr.childBackfillMu.Lock()
	defer s.attr.childBackfillMu.Unlock()

	s.attr.mu.Lock()
	_, pending := s.attr.unlinkedChildren[failure.origin]
	s.attr.mu.Unlock()
	if !pending {
		return false, nil
	}

	defer s.lockGoal(failure.goal, "hold_child_conversation_backfill_error")()
	s.rememberHeldChildConversation(failure.goal, conversation)
	s.armChildBackfillRetry(failure.goal, failure.origin, failure.cause)
	s.logWarn("goal child conversation held after assignment backfill failure", "receipt", true, "goal_id", failure.goal,
		"origin", failure.origin, "conversation_id", conversation, "cause_type", fmt.Sprintf("%T", failure.cause),
		"cause", failure.cause.Error(), "effect", "conversation remains queued until assignment recovery retries")
	return true, nil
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
	if !childGoalHeld(g) {
		return goalID, state, false, nil
	}
	s.rememberHeldChildConversation(goalID, conversation)
	return goalID, state, true, nil
}

func childGoalHeld(g *goal) bool {
	state, blocker := g.body.State, g.body.Blocker
	if seam.GoalChildWorkHeld(state) {
		return true
	}
	return state == seam.GoalBlocked && blocker != nil &&
		(blocker.Kind == BlockerBudgetNotMeasurable || blocker.Kind == BlockerBudgetUsageUnreadable)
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
// before. An ended goal's notification is its own step, never a side effect
// of saving it. Mutating saves hold the goal lock; recovery calls this after a
// fresh load. Release callbacks are dispatched asynchronously.
func (s *Store) releaseResumedChildConversations(g *goal) {
	if childGoalHeld(g) || seam.GoalEnded(g.body.State) || s.goalStopping(g.id()) {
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
	release := slices.Collect(maps.Values(s.childHolds.release))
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
