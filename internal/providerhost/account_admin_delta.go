package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// accountDelta makes one account action a delta: if the provider settings move
// on before it is published, the coordinator re-plans the same action on the
// live settings and publishes that, so an account added meanwhile is kept. The
// rebuilt plan replaces *plan, because the reply, settle and removal effects
// must describe what was published. A replacement key's prepared material
// belongs to the plan it was made for, so it is discarded before re-planning
// (re-planning verifies and prepares the same pasted key again, as before).
// The real guards stay in planAccountUpdate: account_not_found, the standing
// agent default, account_probe_target_changed.
func (a *AccountAdmin) accountDelta(command provideractivation.ProviderCommand, request seam.ProviderAccountUpdate, secret []byte,
	endpoint seam.SurfaceEndpoint, observation *accountProbeObservation, plan *accountUpdatePlan) provideractivation.ProviderCommand {
	return command.WithDelta(provideractivation.ProviderDelta{Op: "account_" + string(request.Action), AccountID: request.AccountID, RouteIDs: plan.routes,
		Rebuild: func(ctx context.Context, live config.Snapshot) (provideractivation.ProviderCommand, error) {
			if live.Config.Providers == nil {
				return provideractivation.ProviderCommand{}, accountError(seam.CodeRouteUnavailable, "account_configuration_unavailable")
			}
			previous := *plan
			*plan = accountUpdatePlan{}
			if err := a.rollbackKey(ctx, request, previous, "settings_moved"); err != nil {
				*plan = previous
				return provideractivation.ProviderCommand{}, err
			}
			next, err := a.planAccountUpdate(ctx, live, request, secret, endpoint, observation)
			if err != nil {
				a.logRefusal(request, err, 0)
				return provideractivation.ProviderCommand{}, err
			}
			*plan = next
			return next.command, nil
		}})
}
