package providerhost

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type readinessSignal struct {
	at    time.Time
	ok    bool
	cause string
}

func (r *AdminReader) projectRouteReadiness(ctx context.Context, operationID seam.OpaqueID, revision uint64,
	desired providerconfig.Desired, routes []seam.ProviderTopologyRoute) {
	refs := make(map[string]providerconfig.CredentialReference, len(desired.Credentials))
	for _, reference := range desired.Credentials {
		refs[reference.ID] = reference
	}
	log := slog.Default()
	if r.resources != nil && r.resources.log != nil {
		log = r.resources.log
	}
	for i := range routes {
		route := &routes[i]
		r.projectOneRouteReadiness(ctx, operationID, revision, refs, route)
		log.Debug("provider route readiness projected", "module", "providerhost", "operation_id", operationID,
			"configuration_revision", revision, "route_instance_id", route.ID, "route_generation", route.Generation,
			"credential_evidence", route.Evidence.Credential, "last_listing_at", readinessLogValue(route.Evidence.LastListingAt),
			"last_listing_ok", readinessLogValue(route.Evidence.LastListingOK), "last_listing_model_count", readinessLogValue(route.Evidence.LastListingModels),
			"last_reply_at", readinessLogValue(route.Evidence.LastReplyAt), "last_reply_ok", readinessLogValue(route.Evidence.LastReplyOK),
			"decision", route.Readiness, "cause", readinessCause(route))
	}
}

func (r *AdminReader) projectOneRouteReadiness(ctx context.Context, operationID seam.OpaqueID, revision uint64,
	refs map[string]providerconfig.CredentialReference, route *seam.ProviderTopologyRoute) {
	route.Evidence.Credential = seam.ProviderCredentialMissing
	if route.CredentialID == "" {
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential reference is not configured.")
		return
	}
	if _, configured := refs[route.CredentialID]; !configured {
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential reference is not configured.")
		return
	}
	if r.resources == nil || r.resources.Credentials == nil {
		route.Evidence.Credential = seam.ProviderCredentialFailed
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential status could not be read.")
		return
	}
	credential, err := r.resources.Credentials.ReadReferenceReadiness(ctx, operationID, route.CredentialID)
	if err != nil {
		route.Evidence.Credential = seam.ProviderCredentialFailed
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential status could not be read.")
		return
	}
	if !credential.Exists {
		route.Evidence.Credential = seam.ProviderCredentialMissing
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential is not resolved.")
		return
	}
	if credential.State == "failed" || credential.State == "resolved" && (credential.CurrentGeneration == nil || *credential.CurrentGeneration < 1) {
		route.Evidence.Credential = seam.ProviderCredentialFailed
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential resolution failed.")
		return
	}
	if credential.State != "resolved" {
		route.Evidence.Credential = seam.ProviderCredentialMissing
		setReadiness(route, seam.ProviderReadinessNeedsAttention, "Credential is not resolved.")
		return
	}
	route.Evidence.Credential = seam.ProviderCredentialResolved
	credentialGeneration := *credential.CurrentGeneration

	signals := []readinessSignal{}
	listingReadFailed := false
	if route.Generation < 1 {
		// A configured route without a runtime generation has no route-scoped
		// discovery coordinate yet; that is not a failed evidence read.
	} else if r.resources.ModelDiscovery == nil {
		listingReadFailed = true
	} else {
		snapshot, readErr := r.resources.ModelDiscovery.ReadRoute(ctx, revision, modeldiscovery.RouteCoordinate{
			AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
			RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: route.Generation,
			CredentialReference: seam.CredentialReferenceID(route.CredentialID),
		})
		if readErr != nil {
			listingReadFailed = true
		} else {
			signal, count := listingSignal(snapshot, credentialGeneration)
			if signal != nil {
				signals = append(signals, *signal)
				route.Evidence.LastListingAt = timePointer(signal.at)
				ok := signal.ok
				route.Evidence.LastListingOK = &ok
				if ok {
					route.Evidence.LastListingModels = count
				}
			}
		}
	}

	useReadFailed := false
	if route.Generation < 1 {
		// No published route generation means there cannot be a matching use.
	} else if r.resources.Usage == nil {
		useReadFailed = true
	} else {
		attempt, readErr := r.resources.Usage.ReadLatestProviderRouteAttempt(ctx, operationID, usage.ProviderRouteAttemptCoordinate{
			AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
			RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: route.Generation,
			CredentialReferenceID: seam.CredentialReferenceID(route.CredentialID), CredentialGeneration: credentialGeneration,
		})
		if readErr != nil {
			useReadFailed = true
		} else if attempt != nil {
			ok := attempt.Outcome == string(seam.OutcomeCompleted)
			route.Evidence.LastReplyAt = timePointer(attempt.FinishedAt)
			route.Evidence.LastReplyOK = &ok
			signals = append(signals, readinessSignal{at: attempt.FinishedAt, ok: ok, cause: "The last provider reply did not complete."})
		}
	}

	if !route.Enabled || route.Availability == "disabled" {
		setReadiness(route, seam.ProviderReadinessNotChecked, "")
		return
	}
	if route.Availability == "unavailable" {
		cause := route.UnavailableMessage
		if cause == "" {
			cause = "The provider route is unavailable."
		}
		setReadiness(route, seam.ProviderReadinessNeedsAttention, cause)
		return
	}
	if listingReadFailed || useReadFailed {
		cause := "Recent provider readiness evidence could not be read."
		if listingReadFailed && !useReadFailed {
			cause = "Model listing evidence could not be read."
		} else if useReadFailed && !listingReadFailed {
			cause = "Recent provider reply evidence could not be read."
		}
		setReadiness(route, seam.ProviderReadinessNeedsAttention, cause)
		return
	}
	if len(signals) == 0 {
		setReadiness(route, seam.ProviderReadinessNotChecked, "")
		return
	}
	latest := signals[0]
	for _, signal := range signals[1:] {
		if signal.at.After(latest.at) || signal.at.Equal(latest.at) && !signal.ok {
			latest = signal
		}
	}
	if latest.ok {
		setReadiness(route, seam.ProviderReadinessReady, "")
		return
	}
	setReadiness(route, seam.ProviderReadinessNeedsAttention, latest.cause)
}

func listingSignal(snapshot modeldiscovery.RouteSnapshot, credentialGeneration int64) (*readinessSignal, *int) {
	var latest *readinessSignal
	var latestCount *int
	consider := func(signal readinessSignal, count *int) {
		if latest == nil || signal.at.After(latest.at) || signal.at.Equal(latest.at) && !signal.ok {
			latest, latestCount = &signal, count
		}
	}
	if latestAttempt := snapshot.LatestAttempt; latestAttempt != nil && latestAttempt.CredentialGeneration == credentialGeneration {
		if latestAttempt.FinishedAt != nil {
			consider(readinessSignal{at: *latestAttempt.FinishedAt, ok: latestAttempt.Outcome == modeldiscovery.Success,
				cause: "The latest model listing did not succeed."}, &latestAttempt.ModelCount)
		}
		if latestAttempt.FinishedAt == nil && latestAttempt.Cause == "refresh_interrupted" && !snapshot.Refreshing {
			consider(readinessSignal{at: latestAttempt.StartedAt, cause: "The latest model listing was interrupted."}, nil)
		}
	}
	if success := snapshot.LastSuccess; success != nil && success.CredentialGeneration == credentialGeneration && success.FinishedAt != nil {
		count := success.ModelCount
		consider(readinessSignal{at: *success.FinishedAt, ok: true}, &count)
	}
	return latest, latestCount
}

func timePointer(value time.Time) *time.Time {
	value = value.UTC()
	return &value
}

func setReadiness(route *seam.ProviderTopologyRoute, readiness seam.ProviderReadiness, cause string) {
	route.Readiness, route.Cause = readiness, cause
}

func readinessCause(route *seam.ProviderTopologyRoute) string {
	if route.Cause != "" {
		return route.Cause
	}
	return "none"
}

func readinessLogValue[T any](value *T) any {
	if value == nil {
		return "not_observed"
	}
	return *value
}
