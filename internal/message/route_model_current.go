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

// Select the host's current route once. Runtime leases qualify the exact route,
// account and credential; the two independently observed config revisions are
// diagnostic and cannot make that active route unavailable.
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
			"route_instance_id", selected.choice.RouteInstanceID, "cause_type", "runtime_config_revision_not_converged")
	}

	if a.readAdmissionConfig != nil {
		revision, currentSettings, err := a.readAdmissionConfig(ctx)
		if err != nil {
			selected.settingsErr = err
			return selected
		}
		selected.revision, selected.settings = revision, currentSettings
	} else {
		selected.revision = routeRevision
		if a.readGeneralSettings != nil {
			selected.settings, selected.settingsErr = a.readGeneralSettings(ctx)
		}
	}
	return selected
}
