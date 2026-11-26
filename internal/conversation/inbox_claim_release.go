package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxClaimStuck: the attempt failed (or its write panicked) and no write of
// its own is running, so nobody is going to finish it.
func inboxClaimStuck(a *inboxClaimAttempt) bool {
	return a != nil && !a.ioBusy && (a.aborting || a.ioPanic)
}

// abortInboxClaimLocked undoes a claim in memory at once and leaves the
// transcript record to the background writer. Caller holds f.mu. A claim whose
// dispatch or working-turn link already exists is only detached: a release is
// never authority to undo a handoff.
func (s *Store) abortInboxClaimLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt, cause string) {
	if a == nil || a.ended {
		return
	}
	a.ended = true
	exposed := !inboxClaimStillPreExposureLocked(f, a)
	a.abortOwed = !exposed
	restored := 0
	for i, id := range a.items {
		r := f.inbox[id]
		if r == nil || r.claim != a {
			continue
		}
		// Only the claim's own preparing transition is undone; an item the
		// person removed or edited meanwhile keeps what they did.
		if a.preparing && !exposed && r.item.State == "preparing" && r.item.OperationID == a.operation {
			revision := r.item.Revision + 1
			r.item = a.original[i]
			r.item.Revision = revision
			restored++
		}
		r.claim = nil
		if wake := f.wakes[id]; wake != nil && wake.mergeQualifier != nil && a.abortOwed && inboxClaimOwesFacts(a) {
			r.mergeWakeAbort = a
		}
	}
	a.aborting = false
	if cause != "claim_write_failed" {
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.conversation), 0)
	}
	if exposed {
		s.log.Warn("conversation.inbox.claim_released_after_exposure", "module", "conversation", "conversation_id", a.conversation,
			"operation_id", a.operation, "claim_id", a.id, "boundary", a.boundary, "cause", cause,
			"effect", "the delivery was already handed on, so the items stay with it; only the claim ends")
	} else {
		s.log.Info("conversation.inbox.claim_aborted", "module", "conversation", "conversation_id", a.conversation, "operation_id", a.operation,
			"claim_id", a.id, "boundary", a.boundary, "cause", cause, "items_restored", restored,
			"effect", "no working turn or dispatch was exposed; the abort record is written in the background")
	}
	s.startInboxClaimSettle(f, a)
}

// releaseStuckInboxClaimsLocked undoes every failed claim attempt of one
// conversation. It is how a claim, a read, a rollover or a person's edit gets
// past an attempt that never finished.
func (s *Store) releaseStuckInboxClaimsLocked(ctx context.Context, f *flightMemory, conversation seam.OpaqueID) int {
	seen := map[*inboxClaimAttempt]bool{}
	released := 0
	for _, r := range f.inbox {
		a := r.claim
		if a == nil || a.conversation != conversation || seen[a] || !inboxClaimStuck(a) {
			continue
		}
		seen[a] = true
		s.releaseStuckInboxClaimLocked(ctx, f, a)
		released++
	}
	return released
}

func (s *Store) releaseStuckInboxClaimLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) {
	cause := "attempt_failed"
	if a.ioPanic {
		cause = "claim_write_panicked"
	}
	s.abortInboxClaimLocked(ctx, f, a, cause)
}

// inboxClaimHoldLocked is for owners that act on one record. A failed attempt
// is released first; what is left is a claim some delivery really owns.
func (s *Store) inboxClaimHoldLocked(ctx context.Context, f *flightMemory, r *inboxRecord) error {
	if r.claim != nil && inboxClaimStuck(r.claim) {
		s.releaseStuckInboxClaimLocked(ctx, f, r.claim)
	}
	if r.mutating || r.claim != nil {
		return inboxClaimInProgress()
	}
	return nil
}
