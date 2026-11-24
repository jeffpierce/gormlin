package bridge

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func startupDAGRequest(env Envelope) bool {
	if env.Kind == KindQuery {
		return env.SchemaVersion == seam.DAGRunSummariesQuerySchema || env.SchemaVersion == seam.DAGQuerySchema
	}
	return startupDAGStopRequest(env)
}

func startupDAGStopRequest(env Envelope) bool {
	if env.Kind != KindCommand || env.SchemaVersion != seam.DAGControlSchema {
		return false
	}
	var action struct{ Action seam.DAGTaskAction }
	return json.Unmarshal(env.Payload, &action) == nil &&
		(action.Action == seam.DAGActionStopRun || action.Action == seam.DAGActionCancel)
}

func (r *Router) routeStartupDAG(env Envelope, deps Deps, phase string, arrived time.Time) {
	if deps.StartupDAG != nil {
		deps.DAG = deps.StartupDAG()
	}
	log := newRouteLogger(r.log, string(seam.ModuleBridge), env.CorrelationID).With(
		"owner", "dag_stop", "phase", phase, "schema_version", env.SchemaVersion,
		"elapsed_ms", time.Since(arrived).Milliseconds())
	if deps.DAG == nil || deps.Endpoint == nil || deps.Lanes == nil {
		log.Info("startup DAG stop", "receipt", true, "outcome", "refused", "cause", "dag_stop_owner_unavailable")
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Retained DAG jobs are unavailable while their owner starts.", seam.RefusalStartupIncomplete, log)
		return
	}
	if env.Kind == KindCommand {
		log.Info("startup DAG stop", "receipt", true, "outcome", "routed", "actor_endpoint_id", deps.Endpoint.EndpointID, "lane", seam.LaneCancel)
	}
	r.handleEnvelope(env, deps)
}
