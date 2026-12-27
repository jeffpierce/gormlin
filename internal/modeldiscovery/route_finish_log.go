package modeldiscovery

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeFailureRewarn is how long a route that stays down goes between warnings.
// The identical failures in between are info records; the next warning carries
// their count, so the cause stays in the retained log for as long as the route
// stays down, without one warning per refresh.
const routeFailureRewarn = 15 * time.Minute

// routeFinishMark is how one route instance's last listing ended. It never
// answers a model read; it only decides the level of the next finish record.
type routeFinishMark struct {
	outcome              Outcome
	cause                string
	routeGeneration      int
	credentialReference  seam.CredentialReferenceID
	credentialGeneration int64
	warnedAt             time.Time
	repeats              int // identical failures since warnedAt
}

// sameFailure reports whether o fails the way this mark did, on the same route
// generation and credential. A new cause or a changed route or credential is a
// new failure and is warned about at once.
func (k routeFinishMark) sameFailure(o RouteObservation) bool {
	return k.outcome != Success && k.outcome == o.Outcome && k.cause == o.Cause && k.sameIdentity(o)
}

func (k routeFinishMark) sameIdentity(o RouteObservation) bool {
	return k.routeGeneration == o.Route.RouteGeneration && k.credentialReference == o.Route.CredentialReference &&
		k.credentialGeneration == o.CredentialGeneration
}

type routeFinishDecision struct {
	decision string
	warn     bool
	receipt  bool
	prior    routeFinishMark
	known    bool
	repeats  int
}

// decideRouteFinish records o as the route's last finish and decides its record:
// a failure that changes the route's state is a warning, the same failure again
// is info until routeFailureRewarn has passed, and a success after a failure is a
// receipt so the retained log shows when the model list came back.
func (m *memory) decideRouteFinish(o RouteObservation, now time.Time) routeFinishDecision {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.routeFinish == nil {
		m.routeFinish = map[seam.OpaqueID]routeFinishMark{}
	}
	prior, known := m.routeFinish[o.Route.RouteInstanceID]
	next := routeFinishMark{outcome: o.Outcome, cause: o.Cause, routeGeneration: o.Route.RouteGeneration,
		credentialReference: o.Route.CredentialReference, credentialGeneration: o.CredentialGeneration}
	loopbackOllama := o.Route.RouteTypeID == providerconfig.RouteTypeOllamaLocalProxy ||
		o.Route.RouteTypeID == providerconfig.RouteTypeOllamaSubscriptionLocalRelay
	d := routeFinishDecision{prior: prior, known: known}
	switch {
	case o.Outcome == Success && known && prior.outcome != Success && (!loopbackOllama || prior.sameIdentity(o)):
		d.decision, d.receipt = "listing_recovered", true
	case o.Outcome == Success:
		d.decision = "listing_observed"
	// Ollama's notice reports ollamalocal.Cause, so another cause after it is a new failure.
	case known && loopbackOllama && prior.sameIdentity(o) && prior.outcome != Success && (prior.cause == ollamalocal.Cause) == (o.Cause == ollamalocal.Cause),
		known && prior.sameFailure(o) && now.Sub(prior.warnedAt) < routeFailureRewarn:
		d.decision = "listing_failure_repeated"
		next.warnedAt, next.repeats = prior.warnedAt, prior.repeats+1
		d.repeats = next.repeats
	case known && prior.sameFailure(o):
		d.decision, d.warn, d.repeats = "listing_failure_persists", true, prior.repeats+1
		next.warnedAt = now
	default:
		d.decision, d.warn = "listing_failed", true
		next.warnedAt = now
	}
	m.routeFinish[o.Route.RouteInstanceID] = next
	return d
}

// logRouteFinished writes the one record of how a route listing ended, at the
// level decideRouteFinish chose. It carries fixed cause tokens only, never a
// provider body or credential.
func (a *Authority) logRouteFinished(o RouteObservation, notChat int, finished time.Time) {
	d := a.mem.decideRouteFinish(o, finished)
	attrs := []any{"module", string(seam.ModuleModelDiscovery), "decision", d.decision,
		"observation_id", o.ID, "account_id", o.Route.AccountID, "route_instance_id", o.Route.RouteInstanceID,
		"route_type_id", o.Route.RouteTypeID, "route_generation", o.Route.RouteGeneration,
		"configuration_revision", o.ConfigurationRevision, "credential_reference_id", o.Route.CredentialReference,
		"credential_generation", o.CredentialGeneration, "outcome", o.Outcome, "cause", o.Cause,
		"model_count", o.ModelCount, "not_chat_count", notChat, "provider_request_id", o.ProviderRequestID,
		"elapsed_ms", finished.Sub(o.StartedAt).Milliseconds()}
	if d.known {
		attrs = append(attrs, "prior_outcome", d.prior.outcome, "prior_cause", d.prior.cause)
	}
	if d.repeats > 0 {
		attrs = append(attrs, "failures_since_warning", d.repeats)
	}
	switch {
	case d.warn:
		a.log.Warn("route model discovery failed", append(attrs,
			"effect", "this route's model list was not refreshed; its choices stay stale or absent until a listing succeeds")...)
	case d.receipt:
		a.log.Info("route model discovery recovered", append(attrs, "receipt", true, "effect", "this route's model list is current again")...)
	case o.Outcome != Success && (o.Route.RouteTypeID == providerconfig.RouteTypeOllamaLocalProxy ||
		o.Route.RouteTypeID == providerconfig.RouteTypeOllamaSubscriptionLocalRelay):
		a.log.Debug("route model discovery failed again", attrs...)
	case o.Outcome != Success:
		a.log.Info("route model discovery failed again", attrs...)
	default:
		a.log.Info("route model discovery finished", attrs...)
	}
}
