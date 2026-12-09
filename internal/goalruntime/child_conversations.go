package goalruntime

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxChildConversationRecoveryRetries = 4

var childConversationRecoveryBackoff = [...]time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

type childConversationRecoveryTimer interface{ Stop() bool }

var scheduleChildConversationRecovery = func(delay time.Duration, retry func()) childConversationRecoveryTimer {
	return time.AfterFunc(delay, retry)
}

type childConversationRecoveryKey struct {
	runtime      *Runtime
	conversation seam.OpaqueID
}

type childConversationRecoveryState struct {
	attempts  int
	causeType string
	cause     string
	timer     childConversationRecoveryTimer
	exhausted bool
}

var childConversationRecoveries = struct {
	sync.Mutex
	states map[childConversationRecoveryKey]*childConversationRecoveryState
}{states: make(map[childConversationRecoveryKey]*childConversationRecoveryState)}

var childConversationRecoveryListeners = struct {
	sync.Mutex
	next      uint64
	byRuntime map[*Runtime]map[uint64]func(seam.GoalChildRelease)
}{byRuntime: make(map[*Runtime]map[uint64]func(seam.GoalChildRelease))}

// HoldGoalChildConversation reports whether woken work queued in a goal's
// child conversation waits for the goal (goals/child_conversation.go).
func (r *Runtime) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if err := r.recoverChildConversation(ctx, conversation); err != nil {
		return "", "", true, err
	}
	return r.store.HoldGoalChildConversation(ctx, conversation)
}
func (r *Runtime) OnGoalChildConversationsReleased(release func(seam.GoalChildRelease)) func() {
	if r == nil || r.store == nil || release == nil {
		return func() {}
	}
	childConversationRecoveryListeners.Lock()
	childConversationRecoveryListeners.next++
	id := childConversationRecoveryListeners.next
	if childConversationRecoveryListeners.byRuntime[r] == nil {
		childConversationRecoveryListeners.byRuntime[r] = make(map[uint64]func(seam.GoalChildRelease))
	}
	childConversationRecoveryListeners.byRuntime[r][id] = release
	childConversationRecoveryListeners.Unlock()
	stopStoreListener := r.store.OnGoalChildConversationsReleased(release)
	return func() {
		stopStoreListener()
		childConversationRecoveryListeners.Lock()
		delete(childConversationRecoveryListeners.byRuntime[r], id)
		if len(childConversationRecoveryListeners.byRuntime[r]) == 0 {
			delete(childConversationRecoveryListeners.byRuntime, r)
		}
		childConversationRecoveryListeners.Unlock()
	}
}
func (r *Runtime) RecordUnallocatedUsageAttempt(ctx context.Context, goal, attempt seam.OpaqueID, reason string) error {
	if err := r.store.RecordUnallocatedUsageAttempt(ctx, goal, attempt, reason); err != nil {
		return err
	}
	r.notifyAccountingChange(ctx, goal)
	return nil
}
func (r *Runtime) LinkGoalChildOriginToParentOperation(ctx context.Context, parent, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	return r.store.LinkGoalChildOriginToParentOperation(ctx, parent, origin)
}

var _ seam.GoalAuthority = (*Runtime)(nil)
var _ seam.GoalExecutionSnapshotAuthority = (*Runtime)(nil)
var _ seam.GoalContinuationAuthority = (*Runtime)(nil)
var _ seam.GoalControlEventAuthority = (*Runtime)(nil)
var _ seam.GoalUsageMembershipWriter = (*Runtime)(nil)
var _ seam.GoalChildConversationHolds = (*Runtime)(nil)
var _ seam.GoalUsageUnallocatedWriter = (*Runtime)(nil)

func (r *Runtime) recoverChildConversation(ctx context.Context, conversation seam.OpaqueID) error {
	if err := r.recoverChildConversationOnce(ctx, conversation); err != nil {
		r.holdChildConversationRecovery(ctx, conversation, err)
		return err
	}
	r.finishChildConversationRecovery(conversation)
	return nil
}

func (r *Runtime) recoverChildConversationOnce(ctx context.Context, conversation seam.OpaqueID) error {
	reader, ok := r.childAttributionReader.(interface {
		ReadGoalChildAdmissions(context.Context, seam.OpaqueID) ([]seam.ChildAdmission, error)
	})
	if !ok {
		return nil
	}
	admissions, err := reader.ReadGoalChildAdmissions(ctx, conversation)
	if err != nil {
		return err
	}
	unmatched, err := r.store.RecoverGoalChildConversations(conversation, admissions)
	if err != nil {
		return err
	}
	dag, ok := r.dagRunReader.(interface {
		ReadRetainedGoalChild(context.Context, seam.ChildAdmission) (seam.DAGGoalSource, bool, error)
	})
	if !ok {
		return nil
	}
	for _, admission := range unmatched {
		source, settled, err := dag.ReadRetainedGoalChild(ctx, admission)
		if err != nil {
			return err
		}
		if source.RunGoalID != "" {
			err = r.store.RecoverDAGChildConversation(ctx, conversation, source, settled)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runtime) holdChildConversationRecovery(ctx context.Context, conversation seam.OpaqueID, cause error) {
	if r == nil || r.store == nil || conversation == "" || cause == nil {
		return
	}
	// Register the store's owner-based hold when it can identify an owner. The
	// runtime state also holds this exact conversation while recovery is failing.
	_, _, _, _ = r.store.HoldGoalChildConversation(ctx, conversation)

	key := childConversationRecoveryKey{runtime: r, conversation: conversation}
	causeType, causeText := fmt.Sprintf("%T", cause), cause.Error()
	childConversationRecoveries.Lock()
	state := childConversationRecoveries.states[key]
	if state == nil {
		state = &childConversationRecoveryState{causeType: causeType, cause: causeText}
		childConversationRecoveries.states[key] = state
	} else if state.causeType != causeType || state.cause != causeText {
		state.causeType, state.cause = causeType, causeText
		slog.Default().Warn("goal child conversation recovery cause changed", "module", "goals", "conversation_id", conversation,
			"cause_type", causeType, "cause", causeText, "effect", "queued work remains held while bounded recovery continues")
	}
	if state.exhausted {
		state.attempts, state.exhausted = 0, false
	}
	if state.timer == nil && state.attempts < maxChildConversationRecoveryRetries {
		delay := childConversationRecoveryBackoff[state.attempts]
		state.attempts++
		state.timer = scheduleChildConversationRecovery(delay, func() {
			childConversationRecoveries.Lock()
			if current := childConversationRecoveries.states[key]; current == state {
				current.timer = nil
			}
			childConversationRecoveries.Unlock()
			if err := r.retryChildConversationRecovery(key); err != nil {
				r.holdChildConversationRecovery(context.Background(), conversation, err)
			}
		})
		if state.attempts == 1 {
			slog.Default().Warn("goal child conversation recovery held", "module", "goals", "conversation_id", conversation,
				"cause_type", causeType, "cause", causeText, "retry_in", delay, "effect", "queued work stays held; bounded recovery is scheduled")
		}
	} else if state.timer == nil && !state.exhausted {
		state.exhausted = true
		slog.Default().Warn("goal child conversation recovery retries exhausted", "module", "goals", "conversation_id", conversation,
			"cause_type", causeType, "cause", causeText, "retry_count", state.attempts, "effect", "queued work stays held until another primary turn retries recovery")
	}
	childConversationRecoveries.Unlock()
}

func (r *Runtime) retryChildConversationRecovery(key childConversationRecoveryKey) error {
	if err := r.recoverChildConversationOnce(context.Background(), key.conversation); err != nil {
		return err
	}
	_, _, _, err := r.store.HoldGoalChildConversation(context.Background(), key.conversation)
	if err != nil {
		return err
	}
	r.finishChildConversationRecovery(key.conversation)
	return nil
}

func (r *Runtime) finishChildConversationRecovery(conversation seam.OpaqueID) {
	key := childConversationRecoveryKey{runtime: r, conversation: conversation}
	childConversationRecoveries.Lock()
	state := childConversationRecoveries.states[key]
	if state != nil && state.timer != nil {
		state.timer.Stop()
	}
	delete(childConversationRecoveries.states, key)
	childConversationRecoveries.Unlock()
	if state == nil {
		return
	}
	slog.Default().Info("goal child conversation recovery completed", "module", "goals", "conversation_id", conversation,
		"cause_type", state.causeType, "cause", state.cause, "retry_count", state.attempts, "effect", "the held inbox is scheduled to recheck")
	childConversationRecoveryListeners.Lock()
	listeners := make([]func(seam.GoalChildRelease), 0, len(childConversationRecoveryListeners.byRuntime[r]))
	for _, listener := range childConversationRecoveryListeners.byRuntime[r] {
		listeners = append(listeners, listener)
	}
	childConversationRecoveryListeners.Unlock()
	release := seam.GoalChildRelease{Conversations: []seam.OpaqueID{conversation}}
	for _, listener := range listeners {
		listener(release)
	}
}
