package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// settleFailedWorkAdmission ends, in this process and at once, a work admission
// that entered the boundary and then failed or panicked. Nothing about it is
// held for a later reconcile: the boundary is freed so the next admission,
// WorkInvocationPresence and a detach for this work origin proceed, and the
// dispatch intent is closed and dropped, so the conversation is not left
// reserved and the same command id, retried, is admitted afresh instead of
// meeting a dead owner. Nothing reached a provider (that happens only after the
// message owner queues the job), so there is nothing to wait for. An admission that
// already published its invocation is past this point and is left to its
// handoff. cause is the error or panic value, logged bounded.
func (s *Store) settleFailedWorkAdmission(ctx context.Context, origin, operation seam.OpaqueID, cause any) {
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	held := b.pending != nil && b.pending.operation == operation
	published := held && b.pending.published
	stopRequested := held && b.pending.requested
	if held && !published {
		b.pending = nil
		signalWorkAdmissionBoundaryLocked(b)
	}
	b.mu.Unlock()
	if published {
		return
	}
	conversationID, intentEnded := "", false
	var intentErr error
	if in, ok := dispatchIntentFor(string(operation)); ok {
		conversationID = in.ConversationID
		if in.Active {
			intentErr = settleDispatchIntent(context.WithoutCancel(ctx), string(operation), string(seam.OutcomeInterrupted))
			intentEnded = intentErr == nil
		}
		if !in.PairCommitted {
			journal.mu.Lock()
			delete(journal.intents, string(operation))
			journal.mu.Unlock()
		}
	}
	text := fmt.Sprint(cause)
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	s.log.Warn("conversation.work.admission_settled", "module", "conversation", "decision_point", "work_admission",
		"work_origin_id", origin, "operation_id", operation, "conversation_id", conversationID,
		"boundary_cleared", held, "stop_requested", stopRequested, "intent_closed", intentEnded, "intent_dropped", conversationID != "", "intent_error", fmt.Sprint(intentErr), "cause", text,
		"effect", "the failed admission is over; the next admission or stop for this work origin proceeds and nothing waits for a reconcile")
}
