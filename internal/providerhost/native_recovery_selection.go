package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (o *nativeResourceOwner) ResolveRecovery(ctx context.Context, attempt seam.SavedProviderAttempt) (seam.ManagedRecoveryResolution, error) {
	if o == nil || attempt.Authority == nil {
		return seam.ManagedRecoveryResolution{}, nativeResourceFailure("native_recovery_unavailable")
	}
	binding := attempt.Authority.Binding
	o.mu.RLock()
	bundle, closed := o.routes[nativeRouteKey(string(binding.RouteInstanceID), binding.RouteGeneration)], o.closed
	o.mu.RUnlock()
	if closed {
		return seam.ManagedRecoveryResolution{}, nativeResourceFailure("native_recovery_unavailable")
	}
	if bundle == nil && o.config != nil {
		snapshot, err := o.config.Read(ctx)
		if err != nil {
			return seam.ManagedRecoveryResolution{}, err
		}
		if snapshot.Config.Providers != nil {
			for _, route := range snapshot.Config.Providers.Desired.Routes {
				if route.ID != string(binding.RouteInstanceID) || route.AccountID != string(binding.AccountID) || route.TypeID != string(binding.RouteTypeID) {
					continue
				}
				installation, err := decodeProcessInstallation(route.TypeID, route.Settings)
				if err != nil {
					return seam.ManagedRecoveryResolution{}, err
				}
				bundle, err = o.ensureInstallation(ctx, installation)
				if err != nil {
					return seam.ManagedRecoveryResolution{}, err
				}
				break
			}
		}
	}
	if bundle == nil || bundle.recovery == nil {
		return seam.ManagedRecoveryResolution{}, nativeResourceFailure("native_recovery_unavailable")
	}
	// Existing-home recovery validates its recorded transport/account identity.
	// This selection never changes the saved route or repeats a paid turn.
	return bundle.recovery.ResolveRecovery(ctx, attempt)
}
