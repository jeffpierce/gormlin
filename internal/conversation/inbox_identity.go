package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// inboxIdentityTakenLocked reports whether an id is already held by a queued
// item, an admission, an interrupt retry, a move, a live turn or a wake, not
// only by items currently visible in the inbox. The caller holds f.mu.
func inboxIdentityTakenLocked(f *flightMemory, id seam.OpaqueID) bool {
	return f.inbox[id] != nil || f.inboxSubmissions[id] != nil || f.interruptRetries[id] != nil || f.rehomeAttempts[id] != nil || f.live[id] != nil || f.wakes[id] != nil
}

// inboxIdentityConflict answers a reused id that would otherwise return another
// message's item.
func inboxIdentityConflict() error {
	return admissionConflict("inbox_item_identity_conflict", "This message id already belongs to a different message.")
}
