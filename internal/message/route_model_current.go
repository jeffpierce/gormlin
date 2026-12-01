package message

import (
	"context"
	"fmt"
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

const maxRouteRevisionSelections = 3

// Select the host's route against the accepted configuration revision. If a
// save races selection, refresh the atomic snapshot and select again so the
// accepted envelope and route coordinate always describe one revision.
func (a *Authority) selectCurrentRouteModel(ctx context.Context, cmd seam.SendCommand,
	revision seam.ConfigRevision, settings seam.GeneralSettings) currentRouteSelection {
	selected := currentRouteSelection{revision: revision, settings: settings}
	for attempt := 1; attempt <= maxRouteRevisionSelections; attempt++ {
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
				"route_instance_id", selected.choice.RouteInstanceID, "attempt", attempt, "cause_type", "runtime_config_revision_not_converged")
		}

		if a.readAdmissionConfig == nil {
			selected.revision = routeRevision
			if a.readGeneralSettings != nil {
				selected.settings, selected.settingsErr = a.readGeneralSettings(ctx)
			}
			return selected
		}
		if attempt == maxRouteRevisionSelections {
			envelopeRevision := selected.revision.String()
			routeCoordinateRevision := routeRevision.String()
			selected.provider.release()
			selected.provider, selected.choice = providerSnapshot{}, nil
			typed := seam.TypedError{Code: seam.CodeConfigStale, Phase: seam.PhaseValidation,
				Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
				Resumption: seam.ResumptionManual, Presentation: seam.PresentationTransient,
				Message: "Configuration changed while selecting the provider route; retry the send.",
				UnderlyingCause: seam.UnderlyingCause{Source: "message.runtime", Type: "runtime_revision_repeated_without_convergence",
					Message: fmt.Sprintf("envelope_revision=%s route_revision=%s", envelopeRevision, routeCoordinateRevision)}}
			selected.failure = &typed
			if a.log != nil {
				a.logWith(cmd.OperationID, cmd.TraceID).Info("message: runtime route revision selection did not converge", "receipt", true,
					"decision_point", "runtime_route_revision", "envelope_revision", envelopeRevision,
					"route_revision", routeCoordinateRevision, "attempt", attempt,
					"cause_type", typed.UnderlyingCause.Type)
			}
			return selected
		}
		selected.provider.release()
		selected.provider, selected.choice = providerSnapshot{}, nil
		revision, currentSettings, err := a.readAdmissionConfig(ctx)
		if err != nil {
			selected.settingsErr = err
			return selected
		}
		selected.revision, selected.settings = revision, currentSettings
	}
	return selected
}
