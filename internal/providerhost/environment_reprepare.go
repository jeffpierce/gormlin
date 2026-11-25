package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReprepareEnvironment captures current host environment through native owner
// preparation and publishes new resources without interrupting active leases.
// The command is a delta (re-prepare on whatever the settings are when it
// publishes); the coordinator rebuilds it on the live settings if they moved.
func (r *Resources) ReprepareEnvironment(ctx context.Context, authority *config.Authority) error {
	if r == nil || r.Activation == nil || authority == nil {
		return resourceError("environment_reprepare_unavailable")
	}
	ctx, finish, err := r.beginPreparation(ctx)
	if err != nil {
		return err
	}
	defer finish()
	commandID := seam.NewOpaqueID()
	build := func(ctx context.Context, snapshot config.Snapshot) (provideractivation.ProviderCommand, error) {
		return buildNormalizedCommand(ctx, snapshot, r.Credentials, commandID, providerHostCommandSource, nil)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		return err
	}
	cmd, err := build(ctx, snapshot)
	if err != nil {
		return err
	}
	_, err = r.Activation.RecoverProviders(ctx, cmd.WithDelta(provideractivation.ProviderDelta{Op: "environment_reprepare", Rebuild: build}))
	return err
}
