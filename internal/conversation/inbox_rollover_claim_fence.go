package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// armInboxRolloverClaimFence keeps new claims out of the predecessor while the
// rollover commits. It never waits for or refuses on a claim: a claim that
// failed is released in memory, a claim in progress finishes on its own, and
// delivered or preparing items stay on the predecessor (only pending items
// move). No external callbacks run while flight.mu is held.
func (s *Store) armInboxRolloverClaimFence(ctx context.Context, conversation, command seam.OpaqueID) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if existing := f.rolloverFences[conversation]; existing != "" && existing != command {
		return admissionConflict("context_rollover_other_in_progress", "Another continuation of this conversation is still being finished. Finish or retry that one first.")
	}
	released := s.releaseStuckInboxClaimsLocked(ctx, f, conversation)
	if released > 0 {
		s.log.Info("conversation.context_rollover.claims_released", "module", "conversation", "conversation_id", conversation,
			"command_id", command, "released_claims", released, "effect", "failed claim attempts were undone in memory; the rollover goes ahead")
	}
	if f.rolloverFences == nil {
		f.rolloverFences = make(map[seam.OpaqueID]seam.OpaqueID)
	}
	f.rolloverFences[conversation] = command
	return nil
}

// A rollover fact whose append failed and waits for its retry
// (context_rollover_pending.go), or a committed settlement still in progress,
// keeps the fence across retries. No current caller may use it as permission to resume after restart.
func (s *Store) releaseInboxRolloverClaimFence(conversation, command seam.OpaqueID, record *rolloverRecord) {
	hub.mu.Lock()
	keep := record.pendingErr != nil || record.settling
	hub.mu.Unlock()
	if keep {
		return
	}
	f := s.flight()
	f.mu.Lock()
	if f.rolloverFences[conversation] == command {
		delete(f.rolloverFences, conversation)
	}
	f.mu.Unlock()
}
