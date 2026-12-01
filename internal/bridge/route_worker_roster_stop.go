package bridge

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopChild stops one child worker. It acts first: the operation the page
// named is cancelled before anything is written, and the retained stop (which
// fences a successor and names the latest operation) follows. If the retained
// write fails after the cancel, the person has still stopped the worker; the
// failure and its effect go to the log, not into an error the person cannot
// act on.
func (r *Router) stopChild(ctx context.Context, env Envelope, deps Deps, log *slog.Logger, principal seam.OpaqueID, req seam.WorkerRosterRequest, arrived time.Time) {
	fields := []any{"module", string(seam.ModuleBridge), "receipt", true, "correlation_id", env.CorrelationID,
		"work_origin_id", req.WorkOriginID, "operation_id", req.OperationID}
	log.Info("worker child stop started", append(fields, "queue_ms", time.Since(arrived).Milliseconds())...)
	var acted bool
	var outcome seam.CancelOutcome
	var operation seam.OpaqueID
	if req.OperationID != "" {
		var err error
		if outcome, err = deps.Authority.Cancel(seam.WithCancelActor(ctx, seam.CancelActorOperator, "worker_roster.stop"), req.OperationID); err != nil {
			log.Warn("worker child stop: cancel failed", append(fields, "decision_point", "message_authority_cancel", "cause", err.Error())...)
		} else {
			acted, operation = true, req.OperationID
			log.Info("worker child stop effect", append(fields, "decision_point", "message_authority_cancel", "target_operation_id", operation,
				"outcome", outcome, "elapsed_ms", time.Since(arrived).Milliseconds())...)
		}
	}
	result, err := deps.WorkerRosterStop.StopChildForOperator(ctx, principal, req.WorkOriginID)
	if err != nil {
		var pending *seam.WorkAdmissionUnsettledError
		_, cause := workerRosterFailureCause(err)
		if cause == "" {
			cause = "the retained worker state is unavailable"
		}
		message := "The child could not be stopped: " + cause
		effect := "the stop did not reach the worker"
		if errors.As(err, &pending) && pending != nil {
			message = "This agent is still starting, so Stop could not reach it yet. Try again in a moment."
			fields = append(fields, "pending_operation_id", pending.OperationID)
		}
		if acted {
			effect = "the running operation was cancelled; the retained stop was not written, so a successor the parent has queued could still start"
		}
		log.Warn("worker child stop: retained stop failed", append(fields, "cause", cause, "effect", effect, "elapsed_ms", time.Since(arrived).Milliseconds())...)
		if acted {
			r.postChildStop(env, seam.WorkerRosterStopOutcome{Disposition: "cancel_requested", OperationID: operation, CancelOutcome: outcome})
			return
		}
		r.replyError(env, typedCode(err, seam.CodeRouteUnavailable), message, log)
		return
	}
	if result.Disposition != "cancel_requested" {
		r.postChildStop(env, seam.WorkerRosterStopOutcome{Disposition: result.Disposition, WorkStop: result.WorkStop})
		return
	}
	// The retained stop names the latest accepted operation; it may be newer than the one the page saw.
	if result.Invocation != nil && result.Invocation.Accepted.OperationID != "" && result.Invocation.Accepted.OperationID != operation {
		latest := result.Invocation.Accepted.OperationID
		if latestOutcome, cancelErr := deps.Authority.Cancel(seam.WithCancelActor(ctx, seam.CancelActorOperator, "worker_roster.stop"), latest); cancelErr != nil {
			log.Warn("worker child stop: cancel of the latest operation failed", append(fields, "target_operation_id", latest, "cause", cancelErr.Error())...)
		} else {
			operation, outcome = latest, latestOutcome
			log.Info("worker child stop effect", append(fields, "decision_point", "message_authority_cancel_latest", "target_operation_id", latest,
				"outcome", latestOutcome, "elapsed_ms", time.Since(arrived).Milliseconds())...)
		}
	}
	if result.WorkStop == nil || operation == "" {
		log.Warn("worker child stop: receipt has no exact retained operation", append(fields, "effect", "nothing further was cancelled")...)
	}
	log.Info("worker child stop recorded", append(fields, "target_operation_id", operation, "outcome", outcome, "elapsed_ms", time.Since(arrived).Milliseconds())...)
	r.postChildStop(env, seam.WorkerRosterStopOutcome{Disposition: "cancel_requested", OperationID: operation, WorkStop: result.WorkStop, CancelOutcome: outcome})
}

func (r *Router) postChildStop(env Envelope, outcome seam.WorkerRosterStopOutcome) {
	kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, outcome)
	r.post(kind, payload, env.CorrelationID)
}
