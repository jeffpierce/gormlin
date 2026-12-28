package message

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type currentRouteSelection struct {
	binding     seam.BindingCoordinate
	provider    providerSnapshot
	choice      *seam.RouteModelCoordinate
	revision    seam.ConfigRevision
	settings    seam.GeneralSettings
	settingsErr error
	failure     *seam.TypedError
}

// selectCurrentRouteModel selects the host's route for a send. When settings
// were saved since the send was accepted, the send takes the revision the route
// was selected at and the settings as they are now.
func (a *Authority) selectCurrentRouteModel(ctx context.Context, cmd seam.SendCommand,
	revision seam.ConfigRevision, settings seam.GeneralSettings) currentRouteSelection {
	selected := currentRouteSelection{revision: revision, settings: settings}
	if err := ctx.Err(); err != nil {
		cause := "runtime_admission_cancelled"
		if err == context.DeadlineExceeded {
			cause = "runtime_admission_timeout"
		}
		typed := runtimeAdmissionFailure(cause)
		selected.failure = &typed
		return selected
	}
	selected.binding, selected.provider, selected.choice, selected.failure =
		a.selectRouteModelProvider(ctx, selected.revision, cmd)
	if selected.failure != nil || selected.choice == nil {
		return selected
	}
	routeRevision := seam.ConfigRevisionString(strconv.FormatUint(selected.choice.ConfigurationRevision, 10))
	if selected.revision.String() == routeRevision.String() {
		return selected
	}
	if a.log != nil {
		a.logWith(cmd.OperationID, cmd.TraceID).Debug("message: runtime route revision drift", "decision_point", "runtime_route_revision",
			"config_revision", selected.revision, "route_config_revision", selected.choice.ConfigurationRevision,
			"route_instance_id", selected.choice.RouteInstanceID, "effect", "the send takes the route's revision")
	}
	selected.revision = routeRevision
	if a.readAdmissionConfig != nil {
		_, selected.settings, selected.settingsErr = a.readAdmissionConfig(ctx)
	} else if a.readGeneralSettings != nil {
		selected.settings, selected.settingsErr = a.readGeneralSettings(ctx)
	}
	return selected
}
