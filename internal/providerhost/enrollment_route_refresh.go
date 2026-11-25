package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// withRouteEnrollmentDelta makes the enrollment a delta: one account, payer,
// credential and route added to whatever the provider settings are when it is
// published. If they moved on since this command was built (a debug toggle, a
// sign-in elsewhere, another account added), the coordinator calls the rebuild
// on the live settings, so nothing added in between is lost and the operator's
// sign-in is kept (the prepared material is carried over by the coordinator).
// The real guards stay in prepareRouteEnrollmentCommand: an account, route or
// credential ID that now exists is refused as enrollment_identity_exists.
func (a *EnrollmentAdmin) withRouteEnrollmentDelta(command provideractivation.ProviderCommand, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint) provideractivation.ProviderCommand {
	first := command
	return command.WithDelta(provideractivation.ProviderDelta{Op: "enroll", AccountID: request.AccountID, RouteIDs: []string{request.RouteInstanceID},
		Rebuild: func(ctx context.Context, live config.Snapshot) (provideractivation.ProviderCommand, error) {
			next, err := a.prepareRouteEnrollmentCommand(ctx, live, request, endpoint)
			if err != nil {
				return next, err
			}
			preserveEnrollmentMutationIDs(&next, first, request.CredentialReferenceID)
			return next, nil
		}})
}

func preserveEnrollmentMutationIDs(next *provideractivation.ProviderCommand, prior provideractivation.ProviderCommand, referenceID string) {
	// Preserve the nested mutation identities from the originally saved command.
	for i, plan := range next.Credentials {
		if plan.Target.ReferenceID == referenceID {
			for _, old := range prior.Credentials {
				if old.Target.ReferenceID == referenceID {
					if plan.Enroll != nil && old.Enroll != nil {
						next.Credentials[i].Enroll.CommandID = old.Enroll.CommandID
					}
					if plan.Register != nil && old.Register != nil {
						next.Credentials[i].Register.CommandID = old.Register.CommandID
					}
					if plan.Replace != nil && old.Replace != nil {
						next.Credentials[i].Replace.CommandID = old.Replace.CommandID
					}
				}
			}
		}
	}
}
