package modeldiscovery

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func applyModelAvailabilityMarks(models *[]seam.ProviderModel, marks []RouteObservation, route RouteCoordinate,
	revision uint64, credentialGeneration int64) error {
	latest := make(map[string]string)
	for _, observation := range marks {
		mark := observation.ModelAvailability
		if mark != nil && observation.Route == route && observation.ConfigurationRevision == revision &&
			observation.CredentialGeneration == credentialGeneration {
			latest[mark.ModelID] = mark.State
		}
	}
	modelIDs := make([]string, 0, len(latest))
	for modelID := range latest {
		modelIDs = append(modelIDs, modelID)
	}
	sort.Strings(modelIDs)
	for _, modelID := range modelIDs {
		state := latest[modelID]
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
