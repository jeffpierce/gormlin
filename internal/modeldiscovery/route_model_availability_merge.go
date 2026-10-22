package modeldiscovery

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) preserveUnavailableModelMarks(ctx context.Context, revision uint64, route RouteCoordinate,
	credentialGeneration int64, models *[]seam.ProviderModel) error {
	if a == nil || a.db == nil || models == nil || credentialGeneration < 1 {
		return &Error{Cause: "model_availability_merge_invalid"}
	}
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT metadata_json FROM route_model_discovery_observations
		WHERE scope_key=? ORDER BY sequence ASC`, routeScopeKey(route, revision))
	if err != nil {
		return err
	}
	defer rows.Close()
	states := make(map[string]string)
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			return err
		}
		observation, err := decodeRouteObservation(metadata)
		if err != nil {
			return err
		}
		if observation.ModelAvailability != nil && observation.Route == route &&
			observation.ConfigurationRevision == revision && observation.CredentialGeneration == credentialGeneration {
			states[observation.ModelAvailability.ModelID] = observation.ModelAvailability.State
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for modelID, state := range states {
		found := false
		for index := range *models {
			model := &(*models)[index]
			if model.ID != modelID {
				continue
			}
			if state == "unavailable" {
				model.UnavailableReason = seam.ProviderModelUnavailableGeminiRetired
			} else if model.UnavailableReason == seam.ProviderModelUnavailableGeminiRetired {
				model.UnavailableReason = ""
			}
			found = true
			break
		}
		if !found && state == "unavailable" {
			if len(*models) >= seam.ProviderModelLimit {
				return &Error{Cause: "model_availability_inventory_limit"}
			}
			*models = append(*models, seam.ProviderModel{ID: modelID, DisplayName: modelID,
				UnavailableReason: seam.ProviderModelUnavailableGeminiRetired})
		}
	}
	return nil
}
