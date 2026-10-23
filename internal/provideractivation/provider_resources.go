package provideractivation

import (
	"context"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareProviderResources(ctx context.Context, p *providerPreparation) (*providerruntime.Candidate, error) {
	state := p.next.Config.Providers
	projection, err := config.CompileProviderProjection(state.Desired, state.RouteGenerations)
	if err != nil {
		return nil, err
	}
	byRoute := map[string][]seam.BindingCoordinate{}
	for _, binding := range projection.Bindings {
		id := string(binding.Coordinate.RouteInstanceID)
		byRoute[id] = append(byRoute[id], binding.Coordinate)
	}
	owners := []providerruntime.ResourceOwner{}
	bindings := []providerruntime.PreparedBinding{}
	resources := []providerruntime.RouteResource{}
	transferred := false
	defer func() {
		if !transferred {
			a.closePreparedRoutes(owners)
		}
	}()
	for _, route := range activeProviderRoutes(state.Desired) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, excluded := p.command.Excluded[route.ID]; excluded {
			continue
		}
		var resource providerruntime.RouteResource
		var rows []providerruntime.PreparedBinding
		var owner providerruntime.ResourceOwner
		var err error
		if p.reservedRoutes[route.ID] {
			resource, rows, owner, err = a.prepareProviderRoute(ctx, p, route, byRoute[route.ID], projection)
		} else {
			resource, rows, err = a.reuseProviderRoute(ctx, p, route, byRoute[route.ID], projection)
		}
		if err != nil {
			if owner.Close != nil {
				a.closePreparedRoutes([]providerruntime.ResourceOwner{owner})
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var referenceFailure *routeReferenceFailure
			if errors.As(err, &referenceFailure) {
				if err := a.excludePreparedReference(p, referenceFailure.reference, "credential_observe", err); err != nil {
					return nil, err
				}
				continue
			}
			if err := a.excludeProviderRoute(p, route, routeFailureStage(err), err); err != nil {
				return nil, err
			}
			continue
		}
		// A reused route keeps its live runtime resource and has no new owner;
		// the runtime rejects an owner without a closer (rc.2 witness).
		if owner.Close != nil {
			owners = append(owners, owner)
		}
		resources = append(resources, resource)
		bindings = append(bindings, rows...)
	}
	// A later shared-reference failure can exclude a route already prepared in
	// this loop. Its owner remains ours until it is queued exactly once here.
	keptOwners := owners[:0]
	for _, owner := range owners {
		if _, excluded := p.command.Excluded[string(owner.Key.RouteInstanceID)]; excluded {
			a.closePreparedRoutes([]providerruntime.ResourceOwner{owner})
		} else {
			keptOwners = append(keptOwners, owner)
		}
	}
	owners = keptOwners
	keptResources := resources[:0]
	for _, resource := range resources {
		if _, excluded := p.command.Excluded[string(resource.Key.RouteInstanceID)]; !excluded {
			keptResources = append(keptResources, resource)
		}
	}
	resources = keptResources
	keptBindings := bindings[:0]
	for _, binding := range bindings {
		if _, excluded := p.command.Excluded[string(binding.Binding.RouteInstanceID)]; !excluded {
			keptBindings = append(keptBindings, binding)
		}
	}
	bindings = keptBindings
	candidate, err := a.runtime.PrepareRoutes(p.next.Revision, bindings, resources, owners)
	if err != nil {
		return nil, err
	}
	// Ownership transfers when PrepareRoutes succeeds, including zero-resource
	// candidates. An unavailable-row failure must then abort through the registry.
	transferred = true
	ids := make([]string, 0, len(p.command.Excluded))
	for id := range p.command.Excluded {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := candidate.MarkUnavailable(p.command.Excluded[id]); err != nil {
			_ = a.runtime.Abort(context.Background(), candidate)
			return nil, err
		}
	}
	return candidate, nil
}

func exactPreparedAdapters(adapters map[seam.OpaqueID]seam.ProviderAdapter, coordinates []seam.BindingCoordinate) (valid bool) {
	if len(adapters) != len(coordinates) {
		return false
	}
	defer func() {
		if recover() != nil {
			valid = false
		}
	}()
	seen := make(map[seam.OpaqueID]struct{}, len(coordinates))
	for _, coordinate := range coordinates {
		if _, duplicate := seen[coordinate.ModelBindingID]; duplicate {
			return false
		}
		seen[coordinate.ModelBindingID] = struct{}{}
		adapter, ok := adapters[coordinate.ModelBindingID]
		if !ok || adapter == nil || adapter.BindingID() != coordinate.ModelBindingID {
			return false
		}
	}
	for bindingID := range adapters {
		if _, ok := seen[bindingID]; !ok {
			return false
		}
	}
	return true
}

// The factory retains responsibility for resources it does not return. Panic
// payloads can include source data, so only a fixed classification escapes.
func callRouteFactory(ctx context.Context, factory RouteFactory, input RoutePreparation) (route PreparedRoute, err error) {
	defer func() {
		if recover() != nil {
			err = failure("route_factory_panicked")
		}
	}()
	return factory(ctx, input)
}
