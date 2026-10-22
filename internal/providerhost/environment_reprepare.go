package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReprepareEnvironment captures current host environment through native owner
// preparation and publishes new resources without interrupting active leases.
func (r *Resources) ReprepareEnvironment(ctx context.Context, authority *config.Authority) error {
	if r == nil || r.Activation == nil || authority == nil {
		return resourceError("environment_reprepare_unavailable")
	}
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
		cmd, err := buildNormalizedCommand(ctx, snapshot, r.Credentials, "", seam.NewOpaqueID(), providerHostCommandSource, nil)
		if err != nil {
			return err
		}
		_, err = r.Activation.RecoverProviders(ctx, cmd)
		if err == nil {
			return nil
		}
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
