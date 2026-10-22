package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InspectWorkerControl keeps durable inspection available after completion and
// makes origin-versus-provider operation identities explicit. It never creates
// a control target by redirecting a child origin to its accepted invocation.
func (a *Authority) InspectWorkerControl(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (out seam.WorkerControlInspection, err error) {
	started := time.Now()
	defer func() {
		if a == nil || a.log == nil {
			return
		}
		code, cause := "", ""
		if err != nil {
			failure := safeWorkerQueryFailure(err, "retained_inspection_failed")
			code, cause = string(failure.Code), failure.Cause
		} else if out.LiveFailure != nil {
			code, cause = string(out.LiveFailure.Code), out.LiveFailure.Cause
		}
		a.log.Info("worker control query observed", "module", "message", "actor_operation_id", actor.OperationID,
			"tool_call_id", actor.ToolCallID, "requested_operation_id", boundedWorkerQueryID(operation), "identity_kind", out.IdentityKind,
			"accepted_operation_id", out.AcceptedOperationID, "state", out.State, "result_available", out.ResultAvailable,
			"live_target_available", out.Target != nil, "error_code", code, "cause_type", cause,
			"control_effect", false, "elapsed_ms", time.Since(started).Milliseconds())
	}()
	if a == nil || ctx == nil {
		return out, workerQueryUnavailable("inspection_authority_unavailable")
	}
	store, ok := a.store.(seam.WorkerControlInspectionStore)
	if !ok {
		return out, workerQueryUnavailable("retained_inspection_unavailable")
	}
	out, err = store.InspectWorkerOperation(ctx, actor, operation)
	if err != nil {
		return out, err
	}
	if out.IdentityKind != "accepted_operation" || !out.RetainedActive {
		return out, nil
	}
	target, liveErr := a.QueryLiveControl(ctx, actor, operation)
	if liveErr != nil {
		out.Reason = "accepted_operation_has_no_qualified_live_target"
		out.LiveFailure = safeWorkerQueryFailure(liveErr, "live_registration_unavailable")
		return out, nil
	}
	out.Target, out.Live, out.Reason = &target, true, "exact_accepted_operation_is_live"
	return out, nil
}

func safeWorkerQueryFailure(err error, cause string) *seam.WorkerControlQueryFailure {
	out := &seam.WorkerControlQueryFailure{Code: "ERR-WORKER-CONTROL-UNAVAILABLE", Source: "message.worker_query", Cause: cause,
		Message: "The retained state is available, but this accepted operation has no qualified live control target."}
	var value seam.TypedError
	var pointer *seam.TypedError
	if errors.As(err, &value) {
		pointer = &value
	} else {
		_ = errors.As(err, &pointer)
	}
	if pointer != nil && pointer.Code != "" {
		out.Code, out.Source, out.Cause = pointer.Code, pointer.UnderlyingCause.Source, pointer.UnderlyingCause.Type
		if pointer.Message != "" {
			out.Message = pointer.Message
		}
	}
	return out
}

func boundedWorkerQueryID(id seam.OpaqueID) seam.OpaqueID {
	if len(id) > 512 {
		return "[oversize-operation-id]"
	}
	return id
}

func workerQueryUnavailable(cause string) error {
	return seam.TypedError{Code: "ERR-WORKER-CONTROL-UNAVAILABLE", Phase: seam.PhaseValidation,
		Message:         "Retained worker inspection is unavailable. This query issued no control action.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.worker_query", Type: cause}}
}
