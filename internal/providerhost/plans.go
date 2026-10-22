package providerhost

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const providerHostCommandSource = "cli"

type BootstrapOptions struct{ CodexExecutable string }
type processRouteSettings = providerconfig.ProcessSettings

func buildProviderCommand(ctx context.Context, snapshot config.Snapshot, options BootstrapOptions, credentials *credentialauthority.Authority) (provideractivation.ProviderCommand, error) {
	return buildProviderCommandWithIdentity(ctx, snapshot, options, credentials, seam.NewOpaqueID(), providerHostCommandSource, nil)
}
func buildProviderCommandWithIdentity(ctx context.Context, snapshot config.Snapshot, options BootstrapOptions, credentials *credentialauthority.Authority, commandID seam.OpaqueID, source string, endpoint *seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	if err := contextErr(ctx); err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	if snapshot.Config.Providers == nil {
		return buildLegacyCommand(snapshot, options, commandID, source, endpoint)
	}
	return buildNormalizedCommand(ctx, snapshot, credentials, "", commandID, source, endpoint)
}

func metadataTargets(desired providerconfig.Desired, generations map[string]int) ([]credentialauthority.ResolveTarget, map[string]credentialauthority.ResolveTarget, error) {
	routes := map[string]providerconfig.Route{}
	refs := map[string]providerconfig.CredentialReference{}
	for _, r := range desired.Routes {
		routes[r.ID] = r
	}
	for _, r := range desired.Credentials {
		refs[r.ID] = r
	}
	projection, err := config.CompileProviderProjection(desired, generations)
	if err != nil {
		return nil, nil, bounded("provider projection", err)
	}
	out := []credentialauthority.ResolveTarget{}
	byBinding := map[string]credentialauthority.ResolveTarget{}
	seen := map[string]bool{}
	for _, projected := range projection.Bindings {
		bindingID := string(projected.Coordinate.ModelBindingID)
		routeID := string(projected.Coordinate.RouteInstanceID)
		r, ok := routes[routeID]
		if !ok || !r.Enabled {
			continue
		}
		ref, ok := refs[r.CredentialID]
		if !ok || !ref.Enabled {
			return nil, nil, hold("enabled route credential reference is missing")
		}
		use, ok := credentialUse(ref.Uses, r.ID, projected.Coordinate.ExecutionMode)
		if !ok {
			return nil, nil, hold("enabled binding credential use is missing")
		}
		target := targetFor(r, ref, use)
		key := metadataKey(target)
		if !seen[key] {
			seen[key] = true
			out = append(out, target)
		}
		byBinding[bindingID] = target
	}
	for _, route := range desired.Routes {
		if !route.Enabled || route.BillingLaneID == "" || routeBindingCount(desired.Bindings, route.ID) != 0 {
			continue
		}
		ref, ok := refs[route.CredentialID]
		if !ok || !ref.Enabled || ref.AccountID != route.AccountID {
			return nil, nil, hold("enabled route credential reference is missing")
		}
		for _, mode := range route.Modes {
			use, ok := credentialUse(ref.Uses, route.ID, mode)
			if !ok {
				return nil, nil, hold("enabled route credential use is missing")
			}
			target := targetFor(route, ref, use)
			key := metadataKey(target)
			if !seen[key] {
				seen[key] = true
				out = append(out, target)
			}
		}
	}
	if len(out) == 0 {
		return nil, byBinding, nil
	}
	return out, byBinding, nil
}

func activationPlans(desired providerconfig.Desired, _ []config.PrivateProviderSourcePlan, metadata []credentialauthority.ActivationMetadata, commandID seam.OpaqueID, _ bool, active map[string]bool) ([]credentialauthority.ActivationPlan, map[string]int64, []credentialauthority.SubjectPinIntent, error) {
	routes := map[string]providerconfig.Route{}
	for _, r := range desired.Routes {
		routes[r.ID] = r
	}
	meta := map[string]credentialauthority.ActivationMetadata{}
	for _, m := range metadata {
		meta[metadataKey(m.Target)] = m
	}
	plans := []credentialauthority.ActivationPlan{}
	grants := map[string]int64{}
	subjects := map[string]credentialauthority.SubjectPinIntent{}
	for _, ref := range desired.Credentials {
		if !ref.Enabled || len(ref.Uses) == 0 {
			continue
		}
		uses := make([]providerconfig.CredentialUse, 0, len(ref.Uses))
		for _, u := range ref.Uses {
			for _, mode := range u.Modes {
				if active[u.RouteID+"\x00"+string(mode)] {
					use := u
					use.Modes = []seam.ExecutionMode{mode}
					uses = append(uses, use)
				}
			}
		}
		if len(uses) == 0 {
			continue
		}
		sort.Slice(uses, func(i, j int) bool {
			if uses[i].RouteID != uses[j].RouteID {
				return uses[i].RouteID < uses[j].RouteID
			}
			return uses[i].Modes[0] < uses[j].Modes[0]
		})
		firstUse := uses[0]
		route, ok := routes[firstUse.RouteID]
		if !ok {
			return nil, nil, nil, hold("credential use names missing route")
		}
		plan := credentialauthority.ActivationPlan{Target: targetFor(route, ref, firstUse)}
		item, ok := meta[metadataKey(plan.Target)]
		if !ok {
			return nil, nil, nil, hold("credential metadata is missing for an active reference")
		}
		plan.Target = item.Target

		plans = append(plans, plan)
	}
	out := make([]credentialauthority.SubjectPinIntent, 0, len(subjects))
	for _, s := range subjects {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return plans, grants, out, nil
}
