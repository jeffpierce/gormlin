package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Resolution is inert: no process or current runtime lease is admitted here.
// Every provider operation owns its independently bounded managed lifetime.
func (a *Authority) resolveManagedRecovery(ctx context.Context, attempt seam.SavedProviderAttempt) (seam.ManagedRecoveryResolution, *seam.TypedError) {
	fail := func(reason string) (seam.ManagedRecoveryResolution, *seam.TypedError) {
		return seam.ManagedRecoveryResolution{}, recoveryFailure(reason, "The original managed provider authority is unavailable. The attempt remains retained.")
	}
	if a.managedRecovery == nil {
		return fail("managed_recovery_transport_unavailable")
	}
	saved := attempt.Authority
	if saved == nil || saved.NativeHome.Validate() != nil {
		return fail("saved_managed_authority_missing")
	}
	resolved, err := a.managedRecovery.ResolveRecovery(ctx, attempt)
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			return seam.ManagedRecoveryResolution{}, &typed
		}
		var pointer *seam.TypedError
		if errors.As(err, &pointer) && pointer != nil {
			copy := *pointer
			return seam.ManagedRecoveryResolution{}, &copy
		}
		return fail("saved_managed_credential_unavailable")
	}
	credential, ok := resolved.Credential.(seam.CodexProtocolCredential)
	if !ok || credential == nil || resolved.Provider == nil {
		return fail("saved_managed_resolution_unavailable")
	}
	return resolved, nil
}
