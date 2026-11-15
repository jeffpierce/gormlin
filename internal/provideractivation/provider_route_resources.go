package provideractivation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeStageFailure struct {
	stage string
	err   error
}

func (e *routeStageFailure) Error() string {
	return "provider route preparation failed: " + routeFailureCause(e.err)
}
func (e *routeStageFailure) Unwrap() error       { return e.err }
func stageFailure(stage string, err error) error { return &routeStageFailure{stage, err} }

type routeReferenceFailure struct {
	reference string
	err       error
}

func (e *routeReferenceFailure) Error() string {
	return "provider credential preparation failed: " + routeFailureCause(e.err)
}
func (e *routeReferenceFailure) Unwrap() error { return e.err }
func routeFailureStage(err error) string {
	var staged *routeStageFailure
	if errors.As(err, &staged) {
		return staged.stage
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && (typed.UnderlyingCause.Source == "providerhost.native-resources" || typed.UnderlyingCause.Source == "provider.codex.managedhome") {
		return "native_resources"
	}
	return "route_factory"
}

func (a *Authority) prepareProviderRoute(ctx context.Context, p *providerPreparation, route providerconfig.Route, coordinates []seam.BindingCoordinate, projection config.ProviderProjection) (providerruntime.RouteResource, []providerruntime.PreparedBinding, providerruntime.ResourceOwner, error) {
	var empty providerruntime.RouteResource
	var owner providerruntime.ResourceOwner
	if _, _, err := providerconfig.EffectiveRoutePolicy(route, p.next.Config.Providers.Desired.Bindings); err != nil {
		return empty, nil, owner, stageFailure("route_policy", failure("route_policy_unresolved"))
	}
	credential := p.byReference[route.CredentialID]
	if credential == nil {
		return empty, nil, owner, stageFailure("credential_observe", failure("route_credential_missing"))
	}
	view, err := credential.BindingView()
	if err != nil {
		return empty, nil, owner, &routeReferenceFailure{route.CredentialID, stageFailure("credential_observe", err)}
	}
	if err := checkRouteCredentialView(route, view); err != nil {
		return empty, nil, owner, &routeReferenceFailure{route.CredentialID, stageFailure("credential_observe", err)}
	}
	nativeHome, err := deriveNativeHome(route, coordinates, view)
	if err != nil {
		return empty, nil, owner, stageFailure("native_resources", err)
	}
	route.Settings = append(json.RawMessage(nil), route.Settings...)
	started := time.Now()
	a.resourceCount.Add(1)
	a.log.Info("provider route preparation started", "module", "config", "component", "provider-activation",
		"command_id", p.command.Config.CommandID, "attempt_id", p.attempt, "route_instance_id", route.ID,
		"account_id", route.AccountID, "route_type_id", route.TypeID, "generation", p.next.Config.Providers.RouteGenerations[route.ID],
		"configuration_revision", p.next.Revision, "resource_count", a.resourceCount.Load())
	owned, err := callRouteFactory(ctx, a.providers.Factory, RoutePreparation{Route: route, ConfigRevision: p.next.Revision,
		Generation: p.next.Config.Providers.RouteGenerations[route.ID], Bindings: append([]seam.BindingCoordinate(nil), coordinates...), NativeHome: nativeHome, Credential: view})
	owner = a.ownPreparedRoute(route.ID, p.next.Config.Providers.RouteGenerations[route.ID], owned)
	if err != nil {
		level := slog.LevelWarn
		if p.command.QuietRepeat {
			level = slog.LevelDebug // a recovery retry of an already-reported failure
		}
		a.log.Log(ctx, level, "provider route preparation failed", "module", "config", "component", "provider-activation",
			"command_id", p.command.Config.CommandID, "attempt_id", p.attempt, "route_instance_id", route.ID,
			"elapsed_ms", time.Since(started).Milliseconds(), "cause", routeFailureCause(err), "effect", "route excluded from publication", "repeat", p.command.QuietRepeat)
		return empty, nil, owner, stageFailure(routeFailureStage(err), err)
	}
	a.log.Info("provider route preparation returned", "module", "config", "component", "provider-activation",
		"command_id", p.command.Config.CommandID, "attempt_id", p.attempt, "route_instance_id", route.ID,
		"elapsed_ms", time.Since(started).Milliseconds(), "adapter_count", len(owned.Adapters), "closer_present", owned.Close != nil)
	if owned.Close == nil || !exactPreparedAdapters(owned.Adapters, coordinates) {
		return empty, nil, owner, stageFailure("adapter_set", failure("route_adapter_set_invalid"))
	}
	if len(coordinates) == 0 && owned.AdapterForModel == nil {
		return empty, nil, owner, stageFailure("adapter_set", failure("route_model_adapter_missing"))
	}
	rows := []providerruntime.PreparedBinding{}
	for _, coordinate := range coordinates {
		adapter := owned.Adapters[coordinate.ModelBindingID]
		if !adapterNativeHomeMatches(adapter, nativeHome) {
			return empty, nil, owner, stageFailure("adapter_set", failure("route_native_home_mismatch"))
		}
		rows = append(rows, providerruntime.PreparedBinding{Binding: coordinate, NativeHome: nativeHome,
			Metadata: projection.Metadata[coordinate.ModelBindingID], CredentialReference: view.CredentialReference,
			CredentialGeneration: view.CredentialGeneration, PinID: view.PinID, PinRevision: view.PinRevision,
			ExpectedAuthClass: view.ExpectedAuthClass, Credential: view.Credential, CredentialExpiresAt: view.CredentialExpiresAt, Adapter: adapter})
	}
	resource := providerruntime.RouteResource{Key: owner.Key, AccountID: seam.OpaqueID(route.AccountID), RouteType: seam.OpaqueID(route.TypeID),
		CredentialReference: view.CredentialReference, CredentialGeneration: view.CredentialGeneration, Credential: view.Credential,
		CredentialExpiresAt: view.CredentialExpiresAt, DiscoverModels: owned.DiscoverModels, AdapterForModel: owned.AdapterForModel}
	return resource, rows, owner, nil
}

func checkRouteCredentialView(route providerconfig.Route, view credentialauthority.PreparedBindingView) (err error) {
	defer func() {
		if recover() != nil {
			err = failure("route_credential_identity_invalid")
		}
	}()
	if view.Credential == nil || view.CredentialReference != seam.CredentialReferenceID(route.CredentialID) ||
		view.CredentialGeneration <= 0 || view.Credential.ReferenceID() != view.CredentialReference ||
		view.Credential.Generation() != view.CredentialGeneration || view.Credential.AuthClass() != view.ExpectedAuthClass {
		return failure("route_credential_identity_invalid")
	}
	return nil
}
