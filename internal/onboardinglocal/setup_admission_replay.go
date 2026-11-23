package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A retained in-memory attempt can be checked without consuming another
// completion credit. Durable reads still require the original pin first.
func (m *Manager) replayPendingSetupAdmission(ctx context.Context, principal seam.OpaqueID, jobID, commandID string, consent seam.LocalModelSetupConsent) (seam.LocalModelSnapshot, error, bool) {
	pending, valid := m.pendingSetupAdmissions()
	if !valid || len(pending) == 0 {
		return seam.LocalModelSnapshot{}, nil, false
	}
	if pending[0].ID != jobID {
		// An earlier admission whose write was not confirmed keeps its own record;
		// it does not stop a different command from starting.
		m.log.Info("onboarding setup start proceeds beside an unconfirmed earlier admission", "module", "onboarding.local", "operation_id", commandID, "unconfirmed_job_id", pending[0].ID)
		return seam.LocalModelSnapshot{}, nil, false
	}
	body, err := decodeSetupJob(pending[0])
	if err != nil || body.PrincipalID != principal || body.CommandID != commandID || body.Consent.toSeam() != consent {
		return seam.LocalModelSnapshot{}, &Error{Cause: "target_mismatch", Message: "The setup command has different approval details."}, true
	}
	snapshot, err := m.readSetupForPrincipalOwned(ctx, principal, commandID)
	return snapshot, err, true
}
