package providerhost

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// saveRouteEnrollmentIntent validates the command's shape and returns it; the
// caller holds it for the life of the request and nothing is stored.
func (a *EnrollmentAdmin) saveRouteEnrollmentIntent(request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	if _, err := json.Marshal(command); err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeConfigInvalid, "enrollment_intent_capacity")
	}
	if !validRouteEnrollmentCommand(command, request, endpoint) {
		a.log.Warn("provider route enrollment command invalid", "module", "providerhost", "command_id", request.CommandID, "cause", "enrollment_intent_invalid")
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_invalid")
	}
	return command, nil
}

func validRouteEnrollmentCommand(command provideractivation.ProviderCommand, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint) bool {
	if command.Config.CommandID != request.CommandID || command.Config.Source != "gui" || len(command.RouteGrantRevisions[request.RouteInstanceID]) != 1 || command.RouteGrantRevisions[request.RouteInstanceID][request.ExecutionMode] != 1 || routeBindingCount(command.Config.Desired.Bindings, request.RouteInstanceID) != 0 {
		return false
	}
	requestRoute, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(request))
	if !ok {
		return false
	}
	routeFound := false
	for _, route := range command.Config.Desired.Routes {
		if route.ID == request.RouteInstanceID && route.AccountID == request.AccountID && route.TypeID == requestRoute.descriptor.ID && route.CredentialID == request.CredentialReferenceID && route.BillingLaneID == request.BillingLaneID && len(route.Modes) == 1 && route.Modes[0] == request.ExecutionMode {
			routeFound = true
			break
		}
	}
	if !routeFound {
		return false
	}
	for _, plan := range command.Credentials {
		if plan.Target.ReferenceID != request.CredentialReferenceID || plan.Enroll == nil || plan.Register == nil || plan.Enroll.SourceID != request.CredentialSourceID || plan.Enroll.AccountID != request.AccountID || plan.Register.ReferenceID != request.CredentialReferenceID {
			continue
		}
		return len(plan.Register.Grants) == 1 && plan.Register.Grants[0].RouteInstanceID == request.RouteInstanceID && plan.Register.Grants[0].Mode == request.ExecutionMode && plan.Register.Grants[0].RouteTypeID == requestRoute.descriptor.ID
	}
	return false
}

func routeBindingCount(bindings []providerconfig.Binding, routeID string) int {
	count := 0
	for _, binding := range bindings {
		if binding.RouteID == routeID && binding.Enabled {
			count++
		}
	}
	return count
}
