package providerhost

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Called only after the canonical authority proved this intent has no receipt.
// A later revision rebases the unchanged selected enrollment onto current desired.
func (a *EnrollmentAdmin) refreshRouteEnrollmentIntent(ctx context.Context, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, prior provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	snapshot, err := a.config.Read(ctx)
	if err != nil {
		return prior, err
	}
	if snapshot.Revision == prior.Config.ExpectedRevision {
		return prior, nil
	}
	request.ExpectedRevision = snapshot.Revision
	next, err := a.prepareRouteEnrollmentCommand(ctx, snapshot, request, endpoint)
	if err != nil {
		return prior, err
	}
	preserveEnrollmentMutationIDs(&next, prior, request.CredentialReferenceID)
	a.log.Info("provider route enrollment rebased after observed revision change", "module", "config", "command_id", request.CommandID, "route_id", request.RouteInstanceID, "prior_revision", prior.Config.ExpectedRevision, "revision", snapshot.Revision)
	return next, nil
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
