package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// inboxIdentityTakenLocked includes uncertain and rehome reservations, not
// only items currently visible in the inbox. The caller holds f.mu.
func inboxIdentityTakenLocked(f *flightMemory, id seam.OpaqueID) bool {
	return f.inbox[id] != nil || f.inboxSubmissions[id] != nil || f.interruptRetries[id] != nil || f.rehomeAttempts[id] != nil || f.live[id] != nil || f.wakes[id] != nil
}

func inboxIdentityConflict() error {
	return admissionConflict("inbox_item_identity_conflict", "This message identity already has different or unverified retained work. Review the saved message before sending again.")
}
