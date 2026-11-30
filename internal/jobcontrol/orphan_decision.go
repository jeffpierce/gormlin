package jobcontrol

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// orphanCause names why an orphan is still unresolved, or "" when its process
// group ended and the record can settle. A resolution that does not say the
// group ended is not a resolution.
func orphanCause(outcome seam.OrphanOutcome, err error) string {
	if err != nil {
		cause := string(errorCode(err))
		var reason interface{ OrphanRecoveryReason() string }
		if errors.As(err, &reason) && reason.OrphanRecoveryReason() != "" {
			cause = reason.OrphanRecoveryReason()
		}
		return cause
	}
	if !outcome.Ended {
		if outcome.Cause != "" {
			return outcome.Cause
		}
		return "orphan_group_end_unconfirmed"
	}
	return ""
}

// orphanSettleReason names the ending the settled record carries: this host
// killed the group, or the group ended with the host that created it.
func orphanSettleReason(outcome seam.OrphanOutcome) string {
	if outcome.Killed {
		return "orphan_group_killed_after_owner_exit"
	}
	return "orphan_group_ended_after_owner_exit"
}
