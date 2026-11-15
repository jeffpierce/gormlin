package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// armInboxRolloverClaimFence excludes claims before rollover examines its
// predecessor. No external callbacks run while flight.mu is held.
func (s *Store) armInboxRolloverClaimFence(conversation, command seam.OpaqueID) error {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if existing := f.rolloverFences[conversation]; existing != "" && existing != command {
		return inboxClaimRecoveryPending()
	}
	for _, r := range f.inbox {
		if r.item.ConversationID == conversation && (r.claim != nil || r.start != nil || r.item.State == "preparing") {
			return inboxClaimRecoveryPending()
		}
	}
	if f.rolloverFences == nil {
		f.rolloverFences = make(map[seam.OpaqueID]seam.OpaqueID)
	}
	f.rolloverFences[conversation] = command
	return nil
}

// An uncertain fact or incomplete committed settlement keeps the fence across
// retries. No current caller may use it as permission to resume after restart.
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
