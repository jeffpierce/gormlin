package conversation

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// wakePublicationReplay checks identity before publication while flight.mu is
// held. A previously consumed or rehomed wake is never recreated or replaced.
func wakePublicationReplay(f *flightMemory, wake seam.WakeAdmission, cmd seam.WakeCreateCommand) (bool, error) {
	if old := f.wakes[wake.WorkOriginID]; old != nil {
		if reflect.DeepEqual(old.admission, wake) && reflect.DeepEqual(old.command, cmd) {
			return true, nil
		}
		return false, admissionConflict("wake_identity_changed", "The retained wake already belongs to a different admission.")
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
