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
	return env.Kind == KindCommand && (env.SchemaVersion == seam.DAGHoldRulingSchema || startupDAGControlRequest(env))
}

func startupDAGControlRequest(env Envelope) bool {
	if env.Kind != KindCommand || env.SchemaVersion != seam.DAGControlSchema {
		return false
	}
	var command seam.DAGTaskCommand
	return json.Unmarshal(env.Payload, &command) == nil &&
		(command.Action == seam.DAGActionStopRun || command.Action == seam.DAGActionCancel || command.PlainRetry() || command.RetainedReviewRuling())
}

func (r *Router) routeStartupDAG(env Envelope, deps Deps, phase string, arrived time.Time) {
	if deps.StartupDAG != nil {
		deps.DAG = deps.StartupDAG()
		deps.DAGHolds, _ = deps.DAG.(seam.DAGHoldControl)
	}
	log := newRouteLogger(r.log, string(seam.ModuleBridge), env.CorrelationID).With(
		"owner", "retained_dag", "phase", phase, "schema_version", env.SchemaVersion,
		"elapsed_ms", time.Since(arrived).Milliseconds())
	if deps.DAG == nil || deps.Endpoint == nil || deps.Lanes == nil {
		log.Info("startup DAG request", "receipt", true, "outcome", "refused", "cause", "dag_owner_unavailable")
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Retained DAG jobs are unavailable while their owner starts.", seam.RefusalStartupIncomplete, log)
		return
	}
	if env.Kind == KindCommand {
		log.Info("startup DAG control", "receipt", true, "outcome", "routed", "actor_endpoint_id", deps.Endpoint.EndpointID)
	}
	r.handleEnvelope(env, deps)
}
