package modeldiscovery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refreshRoute records one owner's exact attempt before provider contact.
// RefreshRoute coordinates callers without changing this observation's identity.
func (a *Authority) refreshRoute(ctx context.Context, revision uint64, route RouteCoordinate, id seam.OpaqueID) (RouteObservation, error) {
	requestCtx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()
	o := RouteObservation{ID: id, StartedAt: time.Now().UTC(), ConfigurationRevision: revision,
		Route: route, Outcome: Unavailable, Cause: "refresh_interrupted"}
	lease, acquireErr := a.runtime.AcquireRoute(requestCtx, revision,
		providerruntime.ResourceKey{RouteInstanceID: route.RouteInstanceID, Generation: route.RouteGeneration},
		route.AccountID, route.RouteTypeID, route.CredentialReference)
	if lease != nil {
		defer lease.Release(context.Background())
	}
	if acquireErr == nil && lease == nil {
		acquireErr = &Error{Cause: "lease_unavailable"}
	}
	if acquireErr == nil {
		snapshot := lease.Snapshot()
		if snapshot.Key.RouteInstanceID != route.RouteInstanceID || snapshot.Key.Generation != route.RouteGeneration ||
			snapshot.AccountID != route.AccountID || snapshot.RouteType != route.RouteTypeID ||
			snapshot.CredentialReference != route.CredentialReference || snapshot.CredentialGeneration < 1 {
			acquireErr = &Error{Cause: "route_mismatch"}
		} else {
			o.CredentialGeneration = snapshot.CredentialGeneration
		}
	}
	startCtx, stopStart := context.WithTimeout(context.WithoutCancel(ctx), PersistenceTimeout)
	sequence, err := a.startRoute(startCtx, o)
	stopStart()
	if err != nil {
		return o, &Error{Cause: "persistence_failed"}
	}
	a.log.Info("route model discovery started", "module", string(seam.ModuleModelDiscovery),
		"observation_id", id, "account_id", route.AccountID, "route_instance_id", route.RouteInstanceID,
		"route_generation", route.RouteGeneration, "configuration_revision", revision,
		"credential_reference_id", route.CredentialReference, "credential_generation", o.CredentialGeneration)
	if acquireErr != nil {
		return a.completeRoute(ctx, sequence, o, nil, Unavailable, classifyRoute(acquireErr))
	}
	if err := requestCtx.Err(); err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, classifyRoute(err))
	}
	credential := lease.Credential()
	if credential == nil || credential.ReferenceID() != route.CredentialReference || credential.Generation() != o.CredentialGeneration {
		return a.completeRoute(ctx, sequence, o, nil, Unavailable, "credential_mismatch")
	}
	list, err := lease.DiscoverModels(requestCtx)
	if requestCtx.Err() != nil {
		err = requestCtx.Err()
	}
	if err != nil {
		outcome := Failed
		var runtimeErr *providerruntime.Error
		if errors.As(err, &runtimeErr) && runtimeErr.Code == "ERR-RUNTIME-DISCOVERY-UNAVAILABLE" {
			outcome = Unavailable
		}
		return a.completeRoute(ctx, sequence, o, nil, outcome, classifyRoute(err))
	}
	models, err := validateModels(list)
	if err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, "invalid_inventory")
	}
	if err := json.Unmarshal(models, &o.Models); err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, "invalid_inventory")
	}
	if err := a.preserveUnavailableModelMarks(ctx, revision, route, o.CredentialGeneration, &o.Models); err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, "model_unavailable_merge_failed")
	}
	models, err = validateModels(seam.ProviderModelList{Models: o.Models, ProviderRequestID: list.ProviderRequestID})
	if err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, "invalid_inventory")
	}
	if err := json.Unmarshal(models, &o.Models); err != nil {
		return a.completeRoute(ctx, sequence, o, nil, Failed, "invalid_inventory")
	}
	o.ModelCount, o.ProviderRequestID = len(o.Models), list.ProviderRequestID
	if o.Models == nil {
		o.Models = []seam.ProviderModel{}
	}
	return a.completeRoute(ctx, sequence, o, models, Success, "inventory_observed")
}

func (a *Authority) completeRoute(ctx context.Context, sequence int64, o RouteObservation, models []byte, outcome Outcome, cause string) (RouteObservation, error) {
	finished := time.Now().UTC()
	o.FinishedAt, o.Outcome, o.Cause = &finished, outcome, cause
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), PersistenceTimeout)
	defer cancel()
	if err := a.finishRoute(persistCtx, sequence, o, models); err != nil {
		a.log.Warn("route model discovery persistence failed", "module", string(seam.ModuleModelDiscovery),
			"observation_id", o.ID, "cause", "persistence_failed")
		return o, &Error{Cause: "persistence_failed"}
	}
	notChat := countNotChat(o.Models)
	a.log.Info("route model discovery finished", "module", string(seam.ModuleModelDiscovery),
		"observation_id", o.ID, "account_id", o.Route.AccountID, "route_instance_id", o.Route.RouteInstanceID,
		"route_generation", o.Route.RouteGeneration, "configuration_revision", o.ConfigurationRevision,
		"credential_generation", o.CredentialGeneration, "outcome", outcome, "cause", cause,
		"model_count", o.ModelCount, "not_chat_count", notChat, "provider_request_id", o.ProviderRequestID,
		"elapsed_ms", finished.Sub(o.StartedAt).Milliseconds())
	if outcome != Success {
		return o, &Error{Cause: cause}
	}
	a.logNotChatModels(ctx, o, notChat)
	return o, nil
}

func classifyRoute(err error) string {
	var runtimeErr *providerruntime.Error
	if errors.As(err, &runtimeErr) {
		switch runtimeErr.Code {
		case "ERR-RUNTIME-ROUTE-IDENTITY":
			return "route_identity_mismatch"
		case "ERR-RUNTIME-ROUTE-CREDENTIAL":
			return "route_credential_mismatch"
		case "ERR-RUNTIME-DISCOVERY-UNAVAILABLE":
			return "discovery_unsupported"
		}
	}
	var own *Error
	if errors.As(err, &own) {
		return own.Cause
	}
	return classify(err)
}
