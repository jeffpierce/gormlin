package message

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteHTTPAttempt records the attempt's identity and decision on its unit. It
// replaces the "message: provider HTTP attempt" receipt and keeps its rules:
// everything a host can word goes through the same redact-and-bound rule as
// the cause message (the classifier's cause, the raw upstream request id, a
// transport_error status that embeds the cause); the rest are Gormlin
// constants or configured ids (config_revision, the binding ids,
// execution_mode, decision, the attempt counters).
func noteHTTPAttempt(unit *diag.Unit, job *dispatchJob, binding seam.BindingCoordinate, result seam.DispatchOutcome,
	failure provider.HTTPRetryFailure, retryable bool, attempt int, wait, total time.Duration, decision, cause string,
	nextWait time.Duration, dispatchErr error) {
	status, requestID := observedHTTPIdentity(result)
	if failure.Status > 0 {
		status, requestID = failure.Status, failure.RequestID
	} else if retryable && failure.Cause != "" {
		status = "transport_error:" + failure.Cause
	}
	if cause == "retry_candidate" && retryable {
		cause = failure.Cause
	}
	_, loggedCause, _ := boundPolicyCause(cause)
	_, loggedRequestID, _ := boundPolicyCause(requestID)
	loggedStatus := status
	if text, ok := status.(string); ok {
		_, loggedStatus, _ = boundPolicyCause(text)
	}
	attrs := []any{
		"config_revision", job.op.configRevision.String(),
		"model_binding_id", binding.ModelBindingID, "account_id", binding.AccountID,
		"route_type_id", binding.RouteTypeID, "route_instance_id", binding.RouteInstanceID,
		"route_generation", binding.RouteGeneration, "vendor_model_id", binding.VendorModelID,
		"execution_mode", binding.ExecutionMode,
		"attempt", attempt, "max_attempts", providerHTTPRetryLimit + 1,
		"status", loggedStatus, "request_id", loggedRequestID, "wait_ms", wait.Milliseconds(),
		"total_wait_ms", total.Milliseconds(), "next_wait_ms", nextWait.Milliseconds(), "decision", decision, "cause", loggedCause,
		"effect_started", result.Started != nil && *result.Started,
	}
	// cause names the class; the failure's own message and classified cause say
	// why. A terminal attempt that carried only the class left the operator with
	// an unactionable receipt.
	attrs = append(attrs, dispatchCauseFields(dispatchErr, result.Failure, cause)...)
	for i := 0; i+1 < len(attrs); i += 2 {
		if key, ok := attrs[i].(string); ok {
			unit.Set(key, attrs[i+1])
		}
	}
}
