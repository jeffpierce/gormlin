package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Child results reach a parent as few times as possible (gormlin_bugs:37,
// :114). Several pending results are always claimed as one batch whose input
// opens with seam.ChildResultDigest. While the parent's turn runs, an ordinary
// route takes them at its next tool boundary (PrepareInboxTurn) and a native
// route that can steer takes them through the same steer as operator input;
// anything else waits for turn end. An idle parent waits a short quiet window
// so results finishing together wake it once.
const (
	childSettleQuiet = 750 * time.Millisecond
	childSettleMax   = 3 * time.Second
	childSettleTick  = 250 * time.Millisecond
	childSteerBudget = 30 * time.Second
)

// childSteerState coalesces the steer attempts for one running native turn:
// one attempt at a time, rerun when input arrived during it, and each item
// offered once per operation so a refused batch is not retried in a loop by
// the inbox signals its own settlement raises. Guarded by a.mu.
type childSteerState struct {
	operation   seam.OpaqueID
	tried       map[seam.OpaqueID]bool
	busy, rerun bool
}

type pendingInboxLister interface {
	ListPendingInboxForConversation(ctx context.Context, conversation, operation seam.OpaqueID) ([]seam.InboxItem, error)
}

// logChildResultDelivery is the one receipt per delivery of child results.
func (a *Authority) logChildResultDelivery(conversation, operation seam.OpaqueID, boundary string, items []seam.InboxItem) {
	var results, inbox []seam.OpaqueID
	for _, item := range items {
		if item.ChildResult != nil {
			results, inbox = append(results, item.ChildResult.ResultID), append(inbox, item.ItemID)
		}
	}
	if len(results) == 0 {
		return
	}
	a.log.Info("message: child results delivered", "module", "message", "conversation_id", conversation, "operation_id", operation,
		"boundary", boundary, "result_count", len(results), "result_ids", results, "item_ids", inbox, "digest", len(results) > 1)
}

func allChildResults(items []seam.InboxItem) bool {
	for _, item := range items {
		if item.ChildResult == nil || item.EditedBy != "" {
			return false
		}
	}
	return len(items) > 0
}

// takeInboxTurnWaited reads and clears the running-turn mark.
func (a *Authority) takeInboxTurnWaited(conversation seam.OpaqueID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	waited := a.inboxTurnWaited[conversation]
	delete(a.inboxTurnWaited, conversation)
	if st := a.childSteers[conversation]; st != nil && !st.busy {
		delete(a.childSteers, conversation)
	}
	return waited
}

func (a *Authority) markInboxTurnWaitedLocked(conversation seam.OpaqueID) {
	if a.inboxTurnWaited == nil {
		a.inboxTurnWaited = map[seam.OpaqueID]bool{}
	}
	a.inboxTurnWaited[conversation] = true
}

// settleChildResults holds an idle wake made only of child results until no
// new one has arrived for childSettleQuiet, at most childSettleMax, so
// children that finish together are one turn. Any other input ends the wait.
func (a *Authority) settleChildResults(ctx context.Context, store seam.InboxStore, conversation seam.OpaqueID, first int) {
	start := time.Now()
	quietSince, count, cause := start, first, "quiet"
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(childSettleTick):
		}
		items, err := store.PrepareInboxStart(ctx, conversation)
		if err != nil || len(items) == 0 {
			cause = "inbox_changed"
			break
		}
		if !allChildResults(items) {
			cause = "other_input"
			break
		}
		if len(items) != count {
			count, quietSince = len(items), time.Now()
		}
		if time.Since(quietSince) >= childSettleQuiet {
			break
		}
		if time.Since(start) >= childSettleMax {
			cause = "cap"
			break
		}
	}
	a.log.Info("message: idle child-result wake settled", "module", "message", "conversation_id", conversation,
		"waited_ms", time.Since(start).Milliseconds(), "first_count", first, "settled_count", count, "cause", cause)
}

// noteRunningTurnInboxLocked runs with a.mu held when queued input finds its
// conversation's turn running. An ordinary turn takes child results at its
// next tool boundary; a native one is offered them through the steer.
func (a *Authority) noteRunningTurnInboxLocked(op *opState) {
	if op == nil || op.terminal || a.closing {
		return
	}
	a.markInboxTurnWaitedLocked(op.conversationID)
	if op.binding.ExecutionMode == seam.ExecutionModeOrdinary {
		return
	}
	if a.childSteers == nil {
		a.childSteers = map[seam.OpaqueID]*childSteerState{}
	}
	st := a.childSteers[op.conversationID]
	if st == nil || (st.operation != op.operationID && !st.busy) {
		st = &childSteerState{operation: op.operationID, tried: map[seam.OpaqueID]bool{}}
		a.childSteers[op.conversationID] = st
	}
	if st.busy {
		st.rerun = true
		return
	}
	st.busy = true
	a.activeWG.Add(1)
	go func(conversation, operation seam.OpaqueID) {
		defer a.activeWG.Done()
		for {
			a.steerPendingChildResults(conversation, operation, st)
			a.mu.Lock()
			again := st.rerun && !a.closing
			st.rerun, st.busy = false, again
			a.mu.Unlock()
			if !again {
				return
			}
		}
	}(op.conversationID, st.operation)
}

// untriedChildResults keeps the steerable child results not yet offered to
// this operation.
func (a *Authority) untriedChildResults(st *childSteerState, pending []seam.InboxItem) []seam.InboxItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []seam.InboxItem
	for _, item := range pending {
		if item.ChildResult == nil || item.EditedBy != "" || item.InterruptOperationID != "" ||
			item.State != seam.InboxStatePending || st.tried[item.ItemID] {
			continue
		}
		out = append(out, item)
	}
	return out
}

// markChildResultsTried records items reserved for a steer of this operation;
// they are not offered to it again, whatever the provider answered.
func (a *Authority) markChildResultsTried(st *childSteerState, items []seam.InboxItem) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, item := range items {
		st.tried[item.ItemID] = true
	}
}
