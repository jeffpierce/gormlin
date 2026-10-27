package provideractivation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func providerHandoff(p *providerPreparation, proposal providerruntime.ActivationProposal) (config.ProviderCommandHandoff, error) {
	h := config.ProviderCommandHandoff{AttemptID: p.attempt, Category: "provider_replacement", Unavailable: p.candidate.Snapshot().Unavailable}
	if p.bootstrap {
		h.Category = "provider_bootstrap"
	}
	if p.reservation != nil {
		h.ReservationReceiptID = seam.OpaqueID(p.reservation.ReceiptID)
	}
	for _, key := range proposal.PriorRouteKeys {
		h.PriorRoutes = append(h.PriorRoutes, config.ProviderRouteKey{RouteInstanceID: key.RouteInstanceID, Generation: key.Generation})
	}
	for _, key := range proposal.NewRouteKeys {
		h.NewRoutes = append(h.NewRoutes, config.ProviderRouteKey{RouteInstanceID: key.RouteInstanceID, Generation: key.Generation})
	}
	for _, prepared := range p.credentials {
		identity, err := prepared.Identity()
		if err != nil {
			return h, err
		}
		h.Credentials = append(h.Credentials, config.ProviderCredentialCoordinate{CredentialReferenceID: seam.CredentialReferenceID(identity.Target.ReferenceID), AccountID: seam.OpaqueID(identity.Target.AccountID), SourceID: seam.OpaqueID(identity.Target.SourceID), SourceRevision: identity.SourceRevision, ReferenceRevision: identity.ReferenceRevision, ResolverRevision: identity.ResolverRevision, Generation: identity.Generation, EffectiveAuthClass: identity.AuthClass, PinID: identity.PinID, PinRevision: identity.PinRevision})
	}
	return h, nil
}
func (a *Authority) checkProviderGrants(ctx context.Context, _ *ledger.WriteTx, p *providerPreparation) error {
	routes := map[string]providerconfig.Route{}
	for _, route := range p.next.Config.Providers.Desired.Routes {
		routes[route.ID] = route
	}
	registry := providerconfig.DefaultRegistry()
	for _, binding := range p.candidate.Snapshot().Bindings {
		c := binding.Binding
		route := routes[string(c.RouteInstanceID)]
		prepared := p.byReference[route.CredentialID]
		if prepared == nil {
			return failure("binding_preparation_missing")
		}
		identity, err := prepared.Identity()
		if err != nil {
			return err
		}
		descriptor, ok := registry.Lookup(route.TypeID)
		if !ok {
			return failure("binding_descriptor_missing")
		}
		generation := identity.Generation
		target := credentialauthority.ResolveTarget{ReferenceID: route.CredentialID, SourceID: identity.Target.SourceID, AccountID: string(c.AccountID), RouteInstanceID: string(c.RouteInstanceID), RouteTypeID: string(c.RouteTypeID), Mode: c.ExecutionMode, ExpectedCredentialClass: descriptor.CredentialClass, ExpectedSourceRevision: identity.SourceRevision, ExpectedReferenceRevision: identity.ReferenceRevision, ExpectedGrantRevision: p.command.GrantRevisions[string(c.ModelBindingID)], ExpectedGeneration: &generation}
		if err = a.providers.Credentials.CheckPreparedBindingTx(ctx, nil, prepared, target); err != nil {
			return err
		}
	}
	for routeID, grantRevisions := range p.command.RouteGrantRevisions {
		var route providerconfig.Route
		found := false
		for _, candidate := range p.next.Config.Providers.Desired.Routes {
			if candidate.ID == routeID {
				route, found = candidate, true
				break
			}
		}
		if !found || len(route.Modes) != len(grantRevisions) || enabledBindingCount(p.next.Config.Providers.Desired.Bindings, route.ID) != 0 {
			return failure("route_grant_target_invalid")
		}
		prepared := p.byReference[route.CredentialID]
		if prepared == nil {
			return failure("route_preparation_missing")
		}
		identity, err := prepared.Identity()
		if err != nil {
			return err
		}
		descriptor, ok := registry.Lookup(route.TypeID)
		if !ok {
			return failure("route_descriptor_missing")
		}
		generation := identity.Generation
		for _, mode := range route.Modes {
			target := credentialauthority.ResolveTarget{ReferenceID: route.CredentialID, SourceID: identity.Target.SourceID, AccountID: route.AccountID, RouteInstanceID: route.ID, RouteTypeID: route.TypeID, Mode: mode, ExpectedCredentialClass: descriptor.CredentialClass, ExpectedSourceRevision: identity.SourceRevision, ExpectedReferenceRevision: identity.ReferenceRevision, ExpectedGrantRevision: grantRevisions[mode], ExpectedGeneration: &generation}
			if err := a.providers.Credentials.CheckPreparedBindingTx(ctx, nil, prepared, target); err != nil {
				return err
			}
		}
	}
	return nil
}
