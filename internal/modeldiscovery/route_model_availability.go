package modeldiscovery

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordModelUnavailable retains a Gemini send refusal in the route inventory.
func (a *Authority) RecordModelUnavailable(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate, status int, cause string) error {
	return a.recordModelAvailability(ctx, operationID, coordinate, "unavailable", status, cause, false)
}

// RecordModelAccepted clears a prior mark only after a real completed send.
func (a *Authority) RecordModelAccepted(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate) error {
	return a.recordModelAvailability(ctx, operationID, coordinate, "accepted", 200, "send_completed", true)
}

func (a *Authority) recordModelAvailability(ctx context.Context, operationID seam.OpaqueID,
	coordinate seam.RouteModelCoordinate, state string, status int, cause string, requireUnavailable bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	route := RouteCoordinate{AccountID: coordinate.AccountID, RouteInstanceID: coordinate.RouteInstanceID,
		RouteTypeID: coordinate.RouteTypeID, RouteGeneration: coordinate.RouteGeneration,
		CredentialReference: coordinate.CredentialReference}
	valid := state == "unavailable" && status == 404 && cause == "model_retired" ||
		state == "accepted" && status == 200 && cause == "send_completed"
	if a == nil || a.db == nil || !valid || !validRoute(route) || operationID == "" ||
		coordinate.ConfigurationRevision == 0 || coordinate.CredentialGeneration < 1 ||
		!boundedText(coordinate.VendorModelID, 256, true) {
		return &Error{Cause: "invalid_model_availability_observation"}
	}
	started := time.Now().UTC()
	o := RouteObservation{ID: seam.NewOpaqueID(), StartedAt: started, ConfigurationRevision: coordinate.ConfigurationRevision,
		Route: route, CredentialGeneration: coordinate.CredentialGeneration, Outcome: Unavailable,
		Cause: "model_availability_observed", ModelAvailability: &ModelAvailabilityObservation{OperationID: operationID,
			ModelID: coordinate.VendorModelID, State: state, HTTPStatus: status, Cause: cause}}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), PersistenceTimeout)
	defer cancel()
	recorded, err := a.persistModelAvailability(persistCtx, &o, requireUnavailable)
	if err != nil {
		receiptCause := "persistence_failed"
		var discoveryErr *Error
		if errors.As(err, &discoveryErr) {
			receiptCause = discoveryErr.Cause
		}
		a.logModelAvailability(o, false, receiptCause, true)
		return &Error{Cause: receiptCause}
	}
	if recorded {
		a.logModelAvailability(o, o.ModelAvailability.Applied, cause, false)
	}
	return nil
}

func (a *Authority) persistModelAvailability(_ context.Context, observation *RouteObservation, requireUnavailable bool) (bool, error) {
	observation.FinishedAt = ptrTime(time.Now().UTC())
	key := routeScopeKey(observation.Route, observation.ConfigurationRevision)
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	mark := observation.ModelAvailability
	sc := m.routeScopes()[key]
	if requireUnavailable {
		if latestModelAvailability(sc, observation.CredentialGeneration, mark.ModelID) != "unavailable" {
			return false, nil
		}
	}
	var inventory []seam.ProviderModel
	changed := false
	if sc != nil && sc.success != nil {
		var err error
		inventory, changed, err = applyModelAvailability(sc.success, observation)
		if err != nil {
			return false, err
		}
		mark.Applied = changed
	}
	if changed {
		observation.ModelCount = len(inventory)
	}
	if sc == nil {
		sc = &routeScope{route: observation.Route, revision: observation.ConfigurationRevision}
		m.route[key] = sc
	}
	sc.seq = m.next()
	sc.latest = clone(observation)
	sc.marks = append(sc.marks, clone(*observation))
	if changed {
		sc.success.Models = inventory
		sc.success.ModelCount = len(inventory)
	}
	return true, nil
}

// latestModelAvailability is the newest availability state recorded in the
// scope for one model at one credential generation.
func latestModelAvailability(sc *routeScope, generation int64, modelID string) string {
	if sc == nil {
		return ""
	}
	for i := len(sc.marks) - 1; i >= 0; i-- {
		o := sc.marks[i]
		if o.CredentialGeneration == generation && o.ModelAvailability.ModelID == modelID {
			return o.ModelAvailability.State
		}
	}
	return ""
}

// applyModelAvailability returns the success inventory with the mark applied;
// changed is false when the mark leaves the inventory as it is.
func applyModelAvailability(success *RouteObservation, event *RouteObservation) ([]seam.ProviderModel, bool, error) {
	if success.Outcome != Success || success.Route != event.Route ||
		success.ConfigurationRevision != event.ConfigurationRevision || success.CredentialGeneration != event.CredentialGeneration {
		return nil, false, nil
	}
	models := clone(success.Models)
	changed := false
	found := false
	for index := range models {
		model := &models[index]
		if model.ID != event.ModelAvailability.ModelID {
			continue
		}
		found = true
		if event.ModelAvailability.State == "unavailable" {
			model.UnavailableReason = seam.ProviderModelUnavailableGeminiRetired
			changed = true
		} else if model.UnavailableReason == seam.ProviderModelUnavailableGeminiRetired {
			model.UnavailableReason = ""
			changed = true
		}
		break
	}
	if !found && event.ModelAvailability.State == "unavailable" {
		if len(models) >= seam.ProviderModelLimit {
			return nil, false, &Error{Cause: "inventory_limit"}
		}
		models = append(models, seam.ProviderModel{ID: event.ModelAvailability.ModelID,
			DisplayName: event.ModelAvailability.ModelID, UnavailableReason: seam.ProviderModelUnavailableGeminiRetired})
		changed = true
	}
	if !changed {
		return nil, false, nil
	}
	encoded, err := validateModels(seam.ProviderModelList{Models: models, ProviderRequestID: success.ProviderRequestID})
	if err != nil {
		return nil, false, err
	}
	var normalized []seam.ProviderModel
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return nil, false, &Error{Cause: "stored_inventory_invalid"}
	}
	return normalized, true, nil
}

func (a *Authority) logModelAvailability(observation RouteObservation, applied bool, cause string, warning bool) {
	if a == nil || a.log == nil || observation.ModelAvailability == nil {
		return
	}
	mark := observation.ModelAvailability
	decision := "mark_model_unavailable"
	if mark.State == "accepted" {
		decision = "clear_model_unavailable"
	}
	attrs := []any{"module", string(seam.ModuleModelDiscovery), "operation_id", mark.OperationID,
		"decision", decision, "cause", cause, "provider_cause", mark.Cause, "state", mark.State,
		"account_id", observation.Route.AccountID, "route_instance_id", observation.Route.RouteInstanceID,
		"route_type_id", observation.Route.RouteTypeID, "route_generation", observation.Route.RouteGeneration,
		"credential_reference_id", observation.Route.CredentialReference,
		"configuration_revision", observation.ConfigurationRevision, "credential_generation", observation.CredentialGeneration,
		"model_id", mark.ModelID, "http_status", mark.HTTPStatus, "observation_id", observation.ID, "applied", applied}
	if warning {
		a.log.Warn("route model availability observation", attrs...)
		return
	}
	a.log.Log(context.Background(), slog.LevelInfo, "route model availability observation", attrs...)
}

func validModelAvailabilityObservation(observation *RouteObservation) bool {
	if observation == nil || observation.ModelAvailability == nil {
		return false
	}
	mark := observation.ModelAvailability
	validState := mark.State == "unavailable" && mark.HTTPStatus == 404 && mark.Cause == "model_retired" ||
		mark.State == "accepted" && mark.HTTPStatus == 200 && mark.Cause == "send_completed"
	return observation.Outcome == Unavailable && observation.FinishedAt != nil &&
		observation.Cause == "model_availability_observed" && observation.CredentialGeneration > 0 &&
		boundedText(string(mark.OperationID), 256, true) && boundedText(mark.ModelID, 256, true) && validState
}

func ptrTime(value time.Time) *time.Time { return &value }
