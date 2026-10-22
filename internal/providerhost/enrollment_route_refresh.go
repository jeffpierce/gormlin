package providerhost

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Called only after the canonical authority proved this intent has no receipt.
// A later revision rebases the unchanged selected enrollment onto current desired.
func (a *EnrollmentAdmin) refreshRouteEnrollmentIntent(ctx context.Context, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, digest string, prior provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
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
	// Preserve the nested mutation identities from the originally saved command.
	for i, plan := range next.Credentials {
		if plan.Target.ReferenceID == request.CredentialReferenceID {
			for _, old := range prior.Credentials {
				if old.Target.ReferenceID == request.CredentialReferenceID {
					next.Credentials[i] = old
				}
			}
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return prior, err
	}
	oldRaw, err := json.Marshal(prior)
	if err != nil {
		return prior, err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return prior, err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE provider_enrollment_commands SET command_json=? WHERE command_id=? AND principal_id=? AND request_digest=? AND command_json=? AND NOT EXISTS(SELECT 1 FROM provider_command_receipts WHERE command_id=?)`, string(raw), request.CommandID, endpoint.PrincipalID, digest, string(oldRaw), request.CommandID)
	if err != nil {
		return prior, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return prior, err
	}
	if changed == 0 {
		_ = tx.Rollback()
		actual, found, readErr := a.readRouteEnrollmentIntent(ctx, request, endpoint, digest)
		if readErr != nil {
			return prior, readErr
		}
		if found {
			return actual, nil
		}
		return prior, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		return prior, err
	}
	a.log.Info("provider route enrollment rebased after observed revision change", "module", "config", "command_id", request.CommandID, "route_id", request.RouteInstanceID, "prior_revision", prior.Config.ExpectedRevision, "revision", snapshot.Revision)
	return next, nil
}
