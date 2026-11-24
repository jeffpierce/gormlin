package bridge

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func startupJobCancelRequest(env Envelope) bool {
	return env.Kind == KindCommand && env.SchemaVersion == SchemaJobsCancel
}

// Both startup surfaces borrow the existing owner and keep their own trusted
// endpoint and close-safe lane admission. Nothing is retained for publication.
func (r *Router) routeStartupJobCancel(env Envelope, deps Deps, phase string, arrived time.Time) {
	log := newRouteLogger(r.log, string(seam.ModuleBridge), env.CorrelationID).With(
		"owner", OwnerCommandJobs, "phase", phase, "schema_version", env.SchemaVersion,
		"elapsed_ms", time.Since(arrived).Milliseconds())
	if deps.Jobs == nil || deps.Endpoint == nil || deps.Lanes == nil {
		log.Info("startup command-job cancel", "receipt", true, "outcome", "refused", "cause", "command_jobs_route_unavailable")
		r.replyErrorCause(env, seam.CodeRouteUnavailable, startupUnavailableMessage, seam.RefusalStartupIncomplete, log)
		return
	}
	log.Info("startup command-job cancel", "receipt", true, "outcome", "routed", "actor_endpoint_id", deps.Endpoint.EndpointID, "lane", seam.LaneCancel)
	r.handleEnvelope(env, deps)
}
