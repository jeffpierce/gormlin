package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// effortBasisOf names where the route model's effort facts came from when
// Gormlin supplied them (OpenAI's catalog), or "provider"/"none".
func effortBasisOf(route *seam.RouteModelCoordinate) (kind, model string) {
	if route == nil || route.Capabilities == nil || route.Capabilities.Effort == nil {
		return "none", ""
	}
	if basis := route.Capabilities.Effort.Basis; basis != nil {
		return basis.Kind, basis.Model
	}
	return "provider", ""
}

// unsentEffortDecision says why a chat/agent/Admin effort is not sent as
// configured ("" when it is) and whether that is a WARN. A substituted level,
// and a missing control the operator chose or Gormlin cannot explain, warn.
// The shared Admin default meeting a model known to take no effort (a chat
// model, an effort-rejecting reasoning model, or a provider-reported
// supported=false) is the expected case, so it stays on the INFO receipt.
// provider_default and an empty setting ask for nothing.
func unsentEffortDecision(op *opState) (reason string, warn bool) {
	settings := op.requestSettings
	if settings == nil || settings.ConfiguredEffort == "" || settings.ConfiguredEffort == seam.ProviderDefaultEffort ||
		settings.ConfiguredEffort == settings.Effort {
		return "", false
	}
	if settings.Effort != "" {
		return "level_not_offered_by_model", true
	}
	if effortFactsUnknown(op.routeModel) {
		return "capabilities_not_yet_observed", false
	}
	if settings.ConfiguredEffortSource == "admin" && knownWithoutEffort(op.routeModel) {
		return "admin_default_not_applicable_to_model", false
	}
	return "model_has_no_effort_control", true
}

func effortFactsUnknown(route *seam.RouteModelCoordinate) bool {
	return route == nil || route.Capabilities == nil || route.Capabilities.Effort == nil
}

// knownWithoutEffort reports a model whose facts positively say it takes no
// effort setting, as opposed to one whose effort facts are missing or unknown.
func knownWithoutEffort(route *seam.RouteModelCoordinate) bool {
	if route == nil || route.Capabilities == nil || route.Capabilities.Effort == nil {
		return false
	}
	effort := route.Capabilities.Effort
	if effort.Basis != nil {
		return effort.Basis.Kind == seam.EffortBasisNotReasoning || effort.Basis.Kind == seam.EffortBasisNotAccepted
	}
	return effort.Supported != nil && !*effort.Supported
}

// warnUnsentConfiguredEffort records, at WARN, a configured effort the
// accepted request does not carry as configured: another of the model's
// levels is sent, or nothing is sent where the setting could matter.
func warnUnsentConfiguredEffort(log *slog.Logger, op *opState, reason string) {
	warnUnsentConfiguredEffortAt(log, op, reason, "acceptance")
}

func warnUnsentConfiguredEffortAt(log *slog.Logger, op *opState, reason, decisionPoint string) {
	settings := op.requestSettings
	var levels []string
	if op.routeModel != nil && op.routeModel.Capabilities != nil {
		levels = seam.AdvertisedEffortLevels(op.routeModel.Capabilities.Effort).Levels
	}
	kind, model := effortBasisOf(op.routeModel)
	log.Warn("message: configured effort not sent as configured", "effect", "the provider receives a different effort than the one configured", "decision_point", decisionPoint,
		"reason", reason, "configured_effort", settings.ConfiguredEffort,
		"configured_effort_source", settings.ConfiguredEffortSource, "native_effort", settings.Effort,
		"effort_source", settings.EffortSource, "offered_levels", levels,
		"thinking_disposition", settings.ThinkingDisposition, "thinking_reason", settings.ThinkingReason,
		"account_id", op.binding.AccountID, "route_instance_id", op.binding.RouteInstanceID,
		"vendor_model_id", op.binding.VendorModelID, "effort_basis", kind, "effort_basis_model", model,
		"config_revision", op.configRevision)
}
