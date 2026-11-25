package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReactivateRoutes retries provider preparation only. It never repeats a turn,
// contacts a paid message endpoint, changes the selected payer or resets login.
func (r *Resources) ReactivateRoutes(ctx context.Context, authority *config.Authority, routeIDs []string) error {
	if r == nil || r.recovery == nil || authority != r.recovery.authority {
		return resourceError("recovery_authority_unavailable")
	}
	for _, id := range routeIDs {
		for _, row := range r.Runtime.Diagnostics().Unavailable {
			if string(row.RouteInstanceID) == id {
				if err := r.recovery.recover(ctx, row); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// quiet marks a background retry of a failure route recovery already reported.
// The command is a delta (reactivate these routes on whatever the settings are
// when it publishes); the coordinator rebuilds it on the live settings if they
// moved, so a concurrent settings save never fails the recovery.
func (r *Resources) reactivateRoutes(ctx context.Context, authority *config.Authority, routeIDs []string, quiet bool) error {
	ctx, finish, err := r.beginPreparation(ctx)
	if err != nil {
		return err
	}
	defer finish()
	commandID := seam.NewOpaqueID()
	build := func(ctx context.Context, snapshot config.Snapshot) (provideractivation.ProviderCommand, error) {
		cmd, err := buildNormalizedCommand(ctx, snapshot, r.Credentials, commandID, providerHostCommandSource, nil)
		if err != nil {
			return cmd, err
		}
		cmd.TargetRoutes = append([]string(nil), routeIDs...)
		cmd.QuietRepeat = quiet
		return cmd, nil
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		return err
	}
	cmd, err := build(ctx, snapshot)
	if err != nil {
		return err
	}
	_, err = r.Activation.ApplyProviders(ctx, cmd.WithDelta(provideractivation.ProviderDelta{Op: "reactivate", RouteIDs: routeIDs, Rebuild: build}))
	return err
}
