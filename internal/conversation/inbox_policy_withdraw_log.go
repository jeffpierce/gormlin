package conversation

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// withdrawalWarnAfter is how many withdrawals of one goal wake in a row fail
// before the one WARN that says they keep failing.
const withdrawalWarnAfter = 3

// withdrawalFailures counts, per goal wake, the withdrawals in a row that
// failed (the placement lease or the transcript write), from the first failure
// until the wake's failing wait ends (withdrawalSettled).
type withdrawalFailures struct {
	mu    sync.Mutex
	items map[seam.OpaqueID]*withdrawalWait
}

type withdrawalWait struct {
	failures              int
	firstCause, lastCause string
}

// withdrawalFailed logs one failed withdrawal of a goal wake. Nothing gives up
// on it: the wake stays pending and out of the batch, and the next gather
// withdraws it again. So each failure is one INFO line with its cause and
// will_retry=true, written whatever the log floor (diag.LogRetried), and the
// withdrawalWarnAfter-th failure in a row adds one WARN, also at every level
// (diag.LogRetryWarn): one per failing wait, not one per gather. An attempt
// that failed with the cancellation itself (its caller's context ended while it
// waited) is the gather stopping, not a failed withdrawal: it is not counted
// and is logged at DEBUG. Any other error is a failed withdrawal with its
// cause, even when the context also ended meanwhile.
func (s *Store) withdrawalFailed(_ context.Context, item seam.InboxItem, stage string, err error) {
	if contextEnded(err) {
		s.log.Debug("conversation.wake.supersede_stopped", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID,
			"stage", stage, "cause", diag.ErrorText(err), "effect", "the gather stops; the wake stays pending for the next one")
		return
	}
	w := &s.withdrawals
	w.mu.Lock()
	if w.items == nil {
		w.items = map[seam.OpaqueID]*withdrawalWait{}
	}
	wait := w.items[item.ItemID]
	if wait == nil {
		wait = &withdrawalWait{}
		w.items[item.ItemID] = wait
	}
	wait.failures++
	wait.lastCause = diag.ErrorText(err)
	if wait.failures == 1 {
		wait.firstCause = wait.lastCause
	}
	failures, first, last := wait.failures, wait.firstCause, wait.lastCause
	w.mu.Unlock()
	args := []any{"module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "stage", stage,
		"cause", last, "failed_withdrawals", failures, "effect", "the wake stays pending and out of this batch; the next gather withdraws it again"}
	diag.LogRetried(s.log, "conversation.wake.supersede_failed", args...)
	if failures == withdrawalWarnAfter {
		diag.LogRetryWarn(s.log, "conversation.wake.supersede_still_failing", append(args, diag.KeyWillRetry, true, "first_cause", first)...)
	}
}

// contextEnded reports an error that is a context's cancellation or deadline.
func contextEnded(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// withdrawalSettled ends a goal wake's failing wait, if it has one: outcome
// withdrawn when the withdrawal finally landed, item_changed when the wake was
// edited or taken meanwhile, no_longer_withdrawn when the policy keeps it. The
// receipt names the first and last cause and is written at every level
// (diag.LogDurable), so a failure retried until it cleared reaches the log at
// the WARN default too.
func (s *Store) withdrawalSettled(item seam.InboxItem, outcome string) {
	w := &s.withdrawals
	w.mu.Lock()
	wait := w.items[item.ItemID]
	delete(w.items, item.ItemID)
	w.mu.Unlock()
	if wait == nil {
		return
	}
	diag.LogDurable(s.log, "conversation.wake.supersede_recovered", "module", "conversation", "receipt", true,
		"conversation_id", item.ConversationID, "item_id", item.ItemID, "outcome", outcome,
		"failed_withdrawals", wait.failures, "first_cause", wait.firstCause, "last_cause", wait.lastCause)
}
