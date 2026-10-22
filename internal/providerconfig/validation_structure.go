package providerconfig

import "github.com/jeffpierce/gormlin/internal/seam"

// ValidateStructure preserves graph, account, payer and grant integrity while
// allowing the activation owner to report unavailable operational routes beside
// their healthy siblings. Desired intent is never rewritten to hide a failure.
func (d Desired) ValidateStructure(registry Registry) ValidationReport {
	report := d.Validate(registry)
	errors := make([]ValidationError, 0, len(report.Errors))
	for _, err := range report.Errors {
		if err.Code != ErrorInvalidSettings && err.Code != ErrorUnknownDescriptor {
			errors = append(errors, err)
		}
	}
	report.Errors = errors
	return report
}

// RoutePreparationError is checked at each actual preparation, including retries.
// Arbitrary settings values and private locators never become operator text.
func RoutePreparationError(route Route, registry Registry) error {
	descriptor, exists := registry.Lookup(route.TypeID)
	cause, message := "", ""
	if !exists {
		cause, message = "route_descriptor_unavailable", "The selected route type is unavailable in this build."
	} else if err := descriptor.ValidateSettings(route.Settings); err != nil {
		cause, message = "route_settings_invalid", "The selected route's settings could not be read by its provider."
	}
	if cause == "" {
		return nil
	}
	chain := []string(nil)
	if cause == "route_settings_invalid" {
		chain = []string{"validation_rule:" + routeSettingsValidationRule(route.Settings, descriptor)}
	}
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationTransient, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "providerconfig", Type: cause, CauseChain: chain}}
}
