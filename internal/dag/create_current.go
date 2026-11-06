package dag

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The UI's revision and volatile route facts are observations. Resolve the
// selected account, route, payer, mode and model against current configuration
// before preparing agents or entering the create writer.
func rebaseDAGCreateChoices(cmd seam.DAGCreateCommand, current config.Snapshot) (seam.DAGCreateCommand, error) {
	cmd.ExpectedConfigRevision = current.Revision
	if cmd.ParentRouteModel != nil {
		choice, err := currentDAGRouteChoice(*cmd.ParentRouteModel, current)
		if err != nil {
			return cmd, err
		}
		cmd.ParentRouteModel = &choice
	}
	cmd.Definition.Tasks = append([]seam.DAGTaskSpec(nil), cmd.Definition.Tasks...)
	for i := range cmd.Definition.Tasks {
		// A pool names no route yet; its member is chosen and checked at admission.
		if cmd.Definition.Tasks[i].RouteModel == nil || cmd.Definition.Tasks[i].RouteModel.IsPool() {
			continue
		}
		choice, err := currentDAGRouteChoice(*cmd.Definition.Tasks[i].RouteModel, current)
		if err != nil {
			return cmd, err
		}
		cmd.Definition.Tasks[i].RouteModel = &choice
	}
	return cmd, nil
}

func currentDAGRouteChoice(choice seam.RouteModelCoordinate, current config.Snapshot) (seam.RouteModelCoordinate, error) {
	if current.Config.Providers == nil {
		return choice, invalid("route_choice_unavailable", "The selected provider route is no longer configured.")
	}
	var routeFound bool
	for _, route := range current.Config.Providers.Desired.Routes {
		if route.ID != string(choice.RouteInstanceID) {
			continue
		}
		if route.AccountID != string(choice.AccountID) || route.TypeID != string(choice.RouteTypeID) {
			return choice, invalid("route_choice_changed", "The selected provider account or route type changed.")
		}
		choice.RouteGeneration = current.Config.Providers.RouteGenerations[route.ID]
		if choice.CredentialReference != seam.CredentialReferenceID(route.CredentialID) {
			choice.CredentialReference = seam.CredentialReferenceID(route.CredentialID)
			choice.ObservationID = ""
			choice.ObservationAt = time.Time{}
			choice.ObservationProvenance = seam.RouteModelObservationUnavailable
		}
		routeFound = true
		break
	}
	if !routeFound {
		return choice, invalid("route_choice_missing", "The selected provider route was removed.")
	}
	choice.ConfigurationRevision = current.Revision
	if _, err := config.RouteModelMetadata(current.Config, choice.RouteModelIntent); err != nil {
		return choice, invalid("route_choice_changed", "The selected account, route, payer or mode is no longer available.")
	}
	return choice, nil
}
