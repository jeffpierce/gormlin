package message

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// A goal that is paused, out of budget or stopped holds the automatic work
// queued in its child conversations (goals/child_conversation.go): agent
// messages, Jobs results, child results and review feedback stay queued,
// unclaimed, and the conversation says why. What the person typed there, and
// their dag_hold answers, run at once and alone. When the goal can run again
// the held work starts and counts against it; an ended goal's held work runs
// outside its budget, except a stopped goal's, which stays queued.

// goalChildHolds is the goal runtime as the inbox asks it about holds.
type goalChildHolds interface {
	HoldGoalChildConversation(context.Context, seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error)
	SubscribeGoalWrites() *statewatch.Signal
}

// goalHoldState is the child conversations whose queued work waits for a
// goal that can release it, and the hold notice each was last shown.
type goalHoldState struct {
	mu       sync.Mutex
	waiting  map[seam.OpaqueID]*goalInboxHold
	shown    map[seam.OpaqueID]seam.OpaqueID // conversation -> notice event id
	watching bool
	kick     chan struct{}
}

type goalInboxHold struct {
	goal  seam.OpaqueID
	state seam.GoalState
}

func (a *Authority) childHolds() goalChildHolds {
	holds, _ := a.goalExecutions.(goalChildHolds)
	return holds
}

// goalChildInboxScope narrows a batch about to start. While a goal holds the
// conversation's automatic work only the person's own input starts.
func (a *Authority) goalChildInboxScope(ctx context.Context, coord seam.AttachmentCoordinate, items []seam.InboxItem) ([]seam.InboxItem, seam.InboxScope) {
	var woken []seam.InboxItem
	for _, item := range items {
		if !seam.InboxScopeDirectOperator.Takes(item) {
			woken = append(woken, item)
		}
	}
	holds := a.childHolds()
	if holds == nil || len(woken) == 0 {
		return items, seam.InboxScopeAll
	}
	a.goalHolds.mu.Lock()
	wait := a.goalHolds.waiting[coord.ConversationID]
	a.goalHolds.mu.Unlock()
	if wait != nil && wait.state == "" {
		return seam.InboxScopeDirectOperator.InScope(items), seam.InboxScopeDirectOperator
	}
	goalID, state, held, err := holds.HoldGoalChildConversation(ctx, coord.ConversationID)
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "goal_id", goalID, "goal_state", state,
		"held_count", len(woken), "item_id", woken[0].ItemID, "decision_point", "goal_child_hold", "receipt", true)
	if err != nil {
		log.Warn("message: goal child hold check failed", "held", held, "cause_type", typedCauseType(err), "cause", err.Error())
	}
	if !held {
		return items, seam.InboxScopeAll
	}
	kept := seam.InboxScopeDirectOperator.InScope(items)
	a.waitForGoal(holds, coord.ConversationID, goalID, state)
	a.showGoalHeld(ctx, coord, goalID, state, woken[0].ItemID)
	log.Info("message: queued work held by goal", "started_count", len(kept),
		"effect", "automatic work stays queued and is not sent; the person's own input starts alone")
	return kept, seam.InboxScopeDirectOperator
}

// runningTurnGoalHold reports a hold on automatic input to a running turn.
func (a *Authority) runningTurnGoalHold(ctx context.Context, conversation, operation, trace seam.OpaqueID, boundary string) error {
	holds := a.childHolds()
	if holds == nil {
		return nil
	}
	goalID, state, held, err := holds.HoldGoalChildConversation(ctx, conversation)
	if err != nil {
		a.logWith(operation, trace).Warn("message: goal child hold check failed", "receipt", true, "decision_point", "goal_child_hold",
			"conversation_id", conversation, "boundary", boundary, "goal_id", goalID, "held", held, "cause_type", typedCauseType(err), "cause", err.Error())
	}
	if held {
		a.logWith(operation, trace).Debug("message: running turn leaves automatic work queued; the goal holds it", "decision_point", "goal_child_hold",
			"conversation_id", conversation, "boundary", boundary, "goal_id", goalID, "goal_state", state)
		return seam.GoalNotActiveHold(goalID, state)
	}
	return err
}

// goalScopedInboxTurn prepares a tool round's batch: only the person's input
// while a goal holds the conversation's automatic work.
func (a *Authority) goalScopedInboxTurn(ctx context.Context, store seam.InboxStore, job *dispatchJob, revision uint64) (seam.InboxBatch, error) {
	target := currentOrdinaryTarget(a, job)
	scoped, ok := a.store.(seam.InboxScopedTurnStore)
	if !ok || a.runningTurnGoalHold(ctx, job.op.conversationID, job.op.operationID, job.op.traceID, "tool_round") == nil {
		return store.PrepareInboxTurn(ctx, target, revision)
	}
	return scoped.PrepareInboxTurnScoped(ctx, target, revision, seam.InboxScopeDirectOperator)
}

// goalHoldsBoundary reports whether goalScopedInboxTurn would leave automatic
// input queued now. It logs nothing: a waiting command asks again and again.
func (a *Authority) goalHoldsBoundary(ctx context.Context, conversation seam.OpaqueID) bool {
	holds := a.childHolds()
	if _, scoped := a.store.(seam.InboxScopedTurnStore); holds == nil || !scoped {
		return false
	}
	_, _, held, err := holds.HoldGoalChildConversation(ctx, conversation)
	return held || err != nil
}

// showGoalHeld tells the conversation once per held wave why its work waits.
func (a *Authority) showGoalHeld(ctx context.Context, coord seam.AttachmentCoordinate, goalID seam.OpaqueID, state seam.GoalState, first seam.OpaqueID) {
	eventID := first + ".goal-held." + seam.OpaqueID(state)
	st := &a.goalHolds
	st.mu.Lock()
	if st.shown[coord.ConversationID] == eventID {
		st.mu.Unlock()
		return
	}
	if st.shown == nil {
		st.shown = map[seam.OpaqueID]seam.OpaqueID{}
	}
	st.shown[coord.ConversationID] = eventID
	st.mu.Unlock()
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "goal_id", goalID, "goal_state", state, "notice_event_id", eventID)
	store, ok := a.store.(seam.ConversationNoticeStore)
	if !ok {
		log.Warn("message: goal hold notice not shown", "notice_reason", "notice_store_unavailable")
		return
	}
	noticeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	notice := seam.ConversationNotice{Code: string(seam.CodeGoalNotActive), Message: goalChildHeldMessage(state), AnchorOperationID: first}
	if _, err := store.RecordConversationNotice(noticeCtx, coord, notice, eventID); err != nil {
		st.mu.Lock()
		delete(st.shown, coord.ConversationID)
		st.mu.Unlock()
		log.Warn("message: goal hold notice not shown", "notice_reason", "notice_record_failed", "cause_type", typedCauseType(err), "cause", err.Error())
	}
}

func goalChildHeldMessage(state seam.GoalState) string {
	switch state {
	case seam.GoalBudgetExhausted:
		return "Held: the goal that started this is out of budget. It picks up when the goal has budget again."
	case seam.GoalStopping:
		return "Held: Stop is in progress for the goal that started this."
	case seam.GoalStopped:
		return "Held: the goal that started this was stopped. The waiting work stays in this inbox."
	case "":
		return "Held: the state of the goal that started this work could not be checked. The waiting work stays in this inbox."
	}
	return "Held: the goal that started this is " + string(state) + ". It picks up when the goal is resumed."
}

// waitForGoal watches a held conversation until its goal lets the work go. A
// stopped goal never does, so its conversation is not watched.
func (a *Authority) waitForGoal(holds goalChildHolds, conversation, goalID seam.OpaqueID, state seam.GoalState) {
	if state == seam.GoalStopped {
		return
	}
	st := &a.goalHolds
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.waiting == nil {
		st.waiting, st.kick = map[seam.OpaqueID]*goalInboxHold{}, make(chan struct{}, 1)
	}
	st.waiting[conversation] = &goalInboxHold{goal: goalID, state: state}
	if st.watching {
		select {
		case st.kick <- struct{}{}:
		default:
		}
		return
	}
	st.watching = true
	go a.watchGoalHolds(holds, st.kick)
}

// watchGoalHolds rechecks the held conversations after every goal write and
// starts the inbox of each one its goal released. It ends when none is held.
func (a *Authority) watchGoalHolds(holds goalChildHolds, kick <-chan struct{}) {
	signal := holds.SubscribeGoalWrites()
	defer signal.Close()
	goalChanged := false
	for a.releaseGoalHolds(holds, goalChanged) {
		select {
		case <-a.stopCh:
			a.goalHolds.mu.Lock()
			a.goalHolds.watching = false
			a.goalHolds.mu.Unlock()
			return
		case <-signal.C():
			goalChanged = true
		case <-kick:
			goalChanged = false
		}
	}
}

// releaseGoalHolds reports whether any conversation is still held.
func (a *Authority) releaseGoalHolds(holds goalChildHolds, goalChanged bool) bool {
	st := &a.goalHolds
	st.mu.Lock()
	waiting := maps.Clone(st.waiting)
	st.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for conversation, wait := range waiting {
		// Recheck lifecycle holds after subscription to catch a concurrent state
		// change. A failed budget/read check waits for a goal signal, so an active
		// goal with unreadable accounting cannot spin the inbox pump.
		if wait.state == "" && !goalChanged {
			continue
		}
		decider, state, held, err := holds.HoldGoalChildConversation(ctx, conversation)
		if held && state != seam.GoalStopped {
			if err != nil {
				a.log.Warn("message: goal child hold recheck failed", "module", "message", "conversation_id", conversation, "goal_id", wait.goal, "cause", err)
			}
			continue
		}
		st.mu.Lock()
		if st.waiting[conversation] != wait {
			st.mu.Unlock()
			continue
		}
		delete(st.waiting, conversation)
		delete(st.shown, conversation)
		st.mu.Unlock()
		log := a.log.With("module", "message", "conversation_id", conversation, "goal_id", wait.goal, "decided_by_goal_id", decider,
			"goal_state", state, "decision_point", "goal_child_release", "receipt", true)
		switch {
		case held:
			log.Info("message: held work stays queued; the goal was stopped", "effect", "the queued work is not sent and is not watched")
			a.scheduleInbox(conversation) // Re-scope the queue to record the Stop notice.
			continue
		case err != nil:
			log.Warn("message: goal child hold check failed; held work released", "cause_type", typedCauseType(err), "cause", err.Error())
		case state == seam.GoalCompleted || state == "":
			log.Info("message: held work released", "effect", "the queued work runs and is not counted against the ended goal")
		default:
			log.Info("message: held work released", "effect", "the queued work runs and counts against the goal")
		}
		a.scheduleInbox(conversation)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.waiting) == 0 {
		st.watching = false
		return false
	}
	return true
}
