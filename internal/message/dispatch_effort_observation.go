package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveEffortFromLateObservation refreshes facts for the exact accepted
// route immediately before request construction. A missing observation is
// not evidence that the model lacks effort control.
func (a *Authority) resolveEffortFromLateObservation(ctx context.Context, job *dispatchJob, log *slog.Logger) {
	op := job.op
	settings := op.requestSettings
	if settings == nil || settings.ConfiguredEffort == "" ||
		settings.ConfiguredEffort == seam.ProviderDefaultEffort || !effortFactsUnknown(job.routeModel) {
		return
	}
	reason := "capabilities_not_yet_observed"
	if a.readRouteModelChoice != nil && job.routeModel != nil {
		latest, _, failure := a.readRouteModelChoice(ctx, op.configRevision, job.routeModel.RouteModelIntent)
		if failure == nil && sameObservedRoute(job.routeModel, &latest) && !effortFactsUnknown(&latest) {
			resolved := seam.CloneModelRequestSettings(settings)
			resolveConfiguredEffort(resolved, latest.Capabilities.Effort)
			job.routeModel = seam.CloneRouteModelCoordinate(&latest)
			// Other goroutines read op.routeModel and op.requestSettings under a.mu
			// (the context meter's acceptedContextBudget, context_budget.go:148-171;
			// the continuation claim): publish the new values under the same lock,
			// built outside it so the reader call and logging hold nothing.
			a.mu.Lock()
			op.routeModel = seam.CloneRouteModelCoordinate(&latest)
			op.requestSettings = resolved
			a.mu.Unlock()
			settings = resolved
			levels := seam.AdvertisedEffortLevels(latest.Capabilities.Effort).Levels
			if settings.Effort == settings.ConfiguredEffort {
				log.Info("message: configured effort resolved from late capabilities", "receipt", true,
					"decision_point", "provider_request", "resolution", "late_capability_observation",
					"configured_effort", settings.ConfiguredEffort, "configured_effort_source", settings.ConfiguredEffortSource,
					"native_effort", settings.Effort, "effort_source", settings.EffortSource,
					"offered_levels", levels, "observation_id", latest.ObservationID,
					"account_id", job.binding.AccountID, "route_instance_id", job.binding.RouteInstanceID,
					"vendor_model_id", job.binding.VendorModelID, "config_revision", op.configRevision)
				return
			}
			reason = "level_not_offered_by_model"
			if settings.Effort == "" && knownWithoutEffort(&latest) {
				reason = "model_has_no_effort_control"
				if settings.ConfiguredEffortSource == "admin" {
					return
				}
			}
		}
	}
	warnUnsentConfiguredEffortAt(log, op, reason, "provider_request")
}

func sameObservedRoute(accepted, latest *seam.RouteModelCoordinate) bool {
	if accepted == nil || latest == nil || !seam.SameRouteModelSelection(accepted.RouteModelIntent, latest.RouteModelIntent) {
		return false
	}
	return accepted.RouteInstanceID == latest.RouteInstanceID && accepted.RouteGeneration == latest.RouteGeneration &&
		accepted.AccountID == latest.AccountID && accepted.RouteTypeID == latest.RouteTypeID &&
		accepted.CredentialReference == latest.CredentialReference && accepted.CredentialGeneration == latest.CredentialGeneration &&
		accepted.ConfigurationRevision == latest.ConfigurationRevision && accepted.BillingLaneID == latest.BillingLaneID &&
		accepted.VendorModelID == latest.VendorModelID && accepted.ExecutionMode == latest.ExecutionMode
}

func resolveConfiguredEffort(settings *seam.ModelRequestSettings, capability *seam.ModelEffortCapability) {
	configured := seam.ResolvedEffort{Value: settings.ConfiguredEffort, Source: settings.ConfiguredEffortSource}
	chat := ""
	if settings.ConfiguredEffortSource == "chat" {
		chat = settings.ConfiguredEffort
	}
	resolved := seam.ResolveConcreteEffort(seam.AdvertisedEffortLevels(capability), chat, configured)
	settings.RequestedEffort, settings.EffortSource = resolved.Value, resolved.Source
	settings.Effort, settings.EffortMode = resolved.Value, seam.ModelEffortExplicit
	if resolved.Value == "" || resolved.Value == seam.ProviderDefaultEffort {
		settings.Effort, settings.EffortMode = "", seam.ModelEffortProviderDefault
	}
}
