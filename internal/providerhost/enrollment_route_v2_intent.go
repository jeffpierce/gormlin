package providerhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func routeEnrollmentDigest(request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint) string {
	// The browser/window generation and the configuration revision are not part
	// of the operator's account-connection intent. Both can change while an
	// accepted command is being observed or retried.
	request.ExpectedRevision = 0
	raw, _ := json.Marshal(struct {
		Schema    string
		Request   seam.ProviderRouteEnrollment
		Principal seam.OpaqueID
	}{seam.ProviderRouteEnrollmentSchema, request, endpoint.PrincipalID})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (a *EnrollmentAdmin) readRouteEnrollmentIntent(_ context.Context, _ seam.ProviderRouteEnrollment, _ seam.SurfaceEndpoint, _ string) (provideractivation.ProviderCommand, bool, error) {
	return provideractivation.ProviderCommand{}, false, nil
}

// saveRouteEnrollmentIntent validates the command's shape and returns it; the
// caller holds it for the life of the request and nothing is stored.
func (a *EnrollmentAdmin) saveRouteEnrollmentIntent(_ context.Context, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, _ string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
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
	if command.Config.CommandID != request.CommandID || command.Config.Source != "gui" || command.Config.Endpoint == nil || command.Config.Endpoint.PrincipalID != endpoint.PrincipalID || len(command.RouteGrantRevisions[request.RouteInstanceID]) != 1 || command.RouteGrantRevisions[request.RouteInstanceID][request.ExecutionMode] != 1 || routeBindingCount(command.Config.Desired.Bindings, request.RouteInstanceID) != 0 {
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
