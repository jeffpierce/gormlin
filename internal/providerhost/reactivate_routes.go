package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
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
func (r *Resources) reactivateRoutes(ctx context.Context, authority *config.Authority, routeIDs []string, quiet bool) error {
	ctx, finish, err := r.beginPreparation(ctx)
	if err != nil {
		return err
	}
	defer finish()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return err
		}
		cmd, err := buildNormalizedCommand(ctx, snapshot, r.Credentials, seam.NewOpaqueID(), providerHostCommandSource, nil)
		if err != nil {
			return err
		}
		cmd.TargetRoutes = append([]string(nil), routeIDs...)
		cmd.QuietRepeat = quiet
		_, err = r.Activation.ApplyProviders(ctx, cmd)
		if err == nil {
			return nil
		}
		// A concurrent config publication invalidates preparation. Re-read the
		// selected route against current authority rather than replaying bytes.
		current, readErr := authority.Read(ctx)
		if readErr != nil || current.Revision == snapshot.Revision {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
