package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareProvider(ctx context.Context, cmd ProviderCommand, bootstrap, automatic bool) (*providerPreparation, error) {
	if err := validateCommandMaterial(cmd); err != nil {
		return nil, err
	}
	if cmd.material != nil && (!a.providers.Credentials.AcceptsMaterial(cmd.material) || !a.config.AcceptsMaterialOwner(cmd.material)) {
		return nil, failure("prepared_material_profile_mismatch")
	}
	prior, err := a.config.Read(ctx)
	if err != nil {
		return nil, err
	}
	inferProviderTargets(&cmd, prior, automatic)
	p := &providerPreparation{command: cmd, prior: prior, bootstrap: bootstrap, attempt: seam.NewOpaqueID()}
	if diag.Retrying(ctx) {
		p.retry = diag.RetryScopeFrom(ctx)
	}
	transferred := false
	defer func() {
		if !transferred {
			a.releaseProviderReservation(p, "preparation_failed")
		}
	}()
	if err := a.adoptProviderExclusions(p); err != nil {
		return nil, err
	}
	// The complete durable graph keeps its authority-owned generations, including
	// routes unavailable in this publication. Only runtime expectation is filtered.
	placeholders := map[string]int{}
	for _, route := range cmd.Config.Desired.Routes {
		placeholders[route.ID] = 1
	}
	state, err := config.BuildProviderState(cmd.Config.Desired, placeholders, providerconfig.DefaultRegistry())
	if err != nil {
		return nil, err
	}
	// The candidate's base is the revision the command's graph was derived from
	// (equal to prior once applyProviders re-applied its delta); publication
	// checks it exactly, so an older graph never replaces newer settings.
	if _, err = a.prepareConfigProviderChange(ctx, cmd.Config.ExpectedRevision, state, cmd); err != nil {
		return nil, err
	}
	projection, err := config.CompileProviderProjection(state.Desired, state.RouteGenerations)
	if err != nil {
		return nil, err
	}
	if err := a.prepareProviderGrants(p, projection); err != nil {
		return nil, err
	}
	generationDecision := decideProviderGenerations(prior, cmd.Config.Desired, cmd.Credentials)
	a.requireLiveReuse(ctx, prior.Revision, cmd.Config.Desired, &generationDecision)
	p.reservedRoutes = generationDecision.reservedIDs
	generations := generationDecision.generations
	a.log.Info("provider generation reuse decided", "module", "config", "component", "provider-activation",
		"operation_id", p.attempt, "attempt_id", p.attempt, "config_revision", prior.Revision,
		"configuration_revision", prior.Revision, "routes_reused", generationDecision.reused,
		"routes_reserved", len(generationDecision.reserve), "reserved_route_causes", generationDecision.causes,
		"receipt", true)
	if len(generationDecision.reserve) > 0 {
		reservation, reserveErr := a.providers.Generations.Reserve(ctx, string(p.attempt), prior.Revision, generationDecision.reserve)
		if reserveErr != nil {
			return nil, reserveErr
		}
		p.reservation = &reservation
		for _, route := range reservation.Routes {
			generations[route.RouteInstanceID] = route.Generation
		}
	}
	state, err = config.BuildProviderState(cmd.Config.Desired, generations, providerconfig.DefaultRegistry())
	if err != nil {
		return nil, err
	}
	change, err := a.prepareConfigProviderChange(ctx, cmd.Config.ExpectedRevision, state, cmd)
	if err != nil {
		return nil, err
	}
	p.prepared, err = a.config.PrepareProviderCommand(ctx, cmd.Config, change)
	if err != nil {
		return nil, err
	}
	p.next = change.Snapshot()
	for id, row := range p.command.Excluded {
		row.Generation = generations[id]
		p.command.Excluded[id] = row
	}
	observationCtx := ctx
	if cmd.material != nil {
		observationCtx = cmd.material.ObservationContext(ctx)
	}
	if err := a.prepareProviderCredentials(observationCtx, p); err != nil {
		discardProviderCredentials(p)
		return nil, err
	}
	p.candidate, err = a.prepareProviderResources(ctx, p)
	if err != nil {
		discardProviderCredentials(p)
		return nil, err
	}
	transferred = true
	return p, nil
}

func (a *Authority) prepareConfigProviderChange(ctx context.Context, revision uint64, state config.ProviderState, cmd ProviderCommand) (*config.PreparedProviderChange, error) {
	if cmd.control != nil {
		return a.config.PrepareProviderChangeFromControl(ctx, revision, state, cmd.Config.RequestLimits, cmd.control)
	}
	return a.config.PrepareProviderChange(ctx, revision, state, cmd.Config.RequestLimits)
}

func activeProviderRoutes(d providerconfig.Desired) []providerconfig.Route {
	vendors, accounts := map[string]bool{}, map[string]bool{}
	for _, vendor := range d.Vendors {
		vendors[vendor.ID] = vendor.Enabled
	}
	for _, account := range d.Accounts {
		accounts[account.ID] = account.Enabled && vendors[account.VendorID]
	}
	out := []providerconfig.Route{}
	for _, route := range d.Routes {
		if route.Enabled && accounts[route.AccountID] {
			out = append(out, route)
		}
	}
	return out
}

func discardProviderCredentials(p *providerPreparation) {
	if p.credentialBatch != nil {
		p.credentialBatch.Discard()
		return
	}
	for _, prepared := range p.credentials {
		prepared.Discard()
	}
}

func (a *Authority) releaseProviderReservation(p *providerPreparation, outcome string) {
	if p.reservation != nil {
		a.providers.Generations.Release(string(p.attempt), outcome)
	}
}
