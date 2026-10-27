package modeldiscovery

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) preserveUnavailableModelMarks(_ context.Context, revision uint64, route RouteCoordinate,
	credentialGeneration int64, models *[]seam.ProviderModel) error {
	if a == nil || a.db == nil || models == nil || credentialGeneration < 1 {
		return &Error{Cause: "model_availability_merge_invalid"}
	}
	states := make(map[string]string)
	m := &a.mem
	m.mu.Lock()
	if sc := m.routeScopes()[routeScopeKey(route, revision)]; sc != nil {
		for _, observation := range sc.marks {
			if observation.Route == route && observation.ConfigurationRevision == revision &&
				observation.CredentialGeneration == credentialGeneration {
				states[observation.ModelAvailability.ModelID] = observation.ModelAvailability.State
			}
		}
	}
	m.mu.Unlock()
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
