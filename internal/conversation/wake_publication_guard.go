package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// wakePublicationReplay says whether the wake is already queued, while flight.mu
// is held: a wake saved under this origin id is replayed as saved. An inbox item,
// submission or move that holds the id for another request is refused.
func wakePublicationReplay(f *flightMemory, wake seam.WakeAdmission, cmd seam.WakeCreateCommand) (bool, error) {
	if f.wakes[wake.WorkOriginID] != nil {
		return true, nil
	}
	if _, exists := f.inbox[wake.WorkOriginID]; exists {
		return false, admissionConflict("wake_inbox_identity_exists", "An inbox item already owns this wake identity; it cannot be replaced.")
	}
	if _, exists := f.inboxSubmissions[wake.WorkOriginID]; exists {
		return false, admissionConflict("wake_inbox_identity_exists", "An inbox submission already owns this wake identity; it cannot be replaced.")
	}
	if _, exists := f.rehomeAttempts[wake.WorkOriginID]; exists {
		return false, admissionConflict("wake_inbox_identity_exists", "An inbox move already owns this wake identity; it cannot be replaced.")
	}
	return false, nil
}
