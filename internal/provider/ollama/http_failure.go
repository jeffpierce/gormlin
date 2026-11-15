package ollama

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// httpFailure records Ollama's non-2xx answer to /api/chat. Ollama's
// sanitized reason stays on the typed cause and the WARN line; the classified
// code picks the operator sentence (internal/outcome/presentation_ollama.go).
func (a *Adapter) httpFailure(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, sink seam.StreamSink,
	resp *http.Response, out seam.DispatchOutcome, plan *requestPlan) (seam.DispatchOutcome, error) {
	requestID := out.Evidence[0].ProviderRequestID
	providerErr := chatHTTPError(resp.StatusCode, resp.Body, a.binding.VendorModelID)
	providerErr.ProviderErrorCode = imageRejectionCode(providerErr.ProviderErrorCode, req)
	level := rejectionLevel(resp.StatusCode)
	if providerErr.ProviderErrorCode == contextLengthExceeded {
		level = slog.LevelInfo // classified as a context overflow (INFO)
	}
	log.Log(ctx, level, "ollama request rejected", "receipt", level == slog.LevelInfo, "cause", "provider_rejected_request", "effect", "reply_not_produced", "status", resp.StatusCode, "error_code", providerErr.ProviderErrorCode,
		"provider_message", providerErr.ProviderMessage, "request_id", requestID, "input_modalities", imageInputFactName(req))
	if providerErr.ProviderErrorCode != "" {
		out.Evidence[0].ProviderErrorCode = providerErr.ProviderErrorCode
	}
	failed := decoder{req: req, sink: sink}
	emitErr := failed.emit(seam.StreamMessageFailed, nil, nil)
	if emitErr == nil {
		out.TerminalEventType, out.StopReason = seam.StreamMessageFailed, seam.StopReasonError
	}
	var observeErr error
	if req.UsageObserver != nil {
		// Keep the provider's rejection separate from its runner evidence. The
		// planned num_ctx remains a plan when the exact runner could not be read.
		observation := observeUsage(withContextWindow(nil, plan.window), requestID, false, plan.window.evidence())
		observation.Reason = "http_error"
		observeErr = recordUsage(ctx, req.UsageObserver, observation)
	}
	if providerErr.ProviderErrorCode == contextLengthExceeded {
		return a.overflowOutcome(ctx, log, req, out, errors.Join(providerErr, emitErr, observeErr), plan.window)
	}
	return out, errors.Join(providerErr, emitErr, observeErr)
}

// sendFailure handles a client.Do failure after the effect marker. A
// connection that never opened carries its own definite failure: nothing was
// written, so the turn is a route failure, not an uncertain one.
func (a *Adapter) sendFailure(log *slog.Logger, out seam.DispatchOutcome, sendErr error) (seam.DispatchOutcome, error) {
	kind := dialFailureKind(sendErr)
	retryStatus := provider.TransportFailureStatus(sendErr)
	written := "unobserved"
	if kind != "" {
		written = "no"
	}
	log.Warn("ollama request send failed", "transport_kind", kind, "request_written", written, "effect", "turn failed")
	if kind == "" {
		if retryStatus != "" {
			out.Evidence = []seam.Evidence{{Source: "ollama.transport", ProviderStatus: retryStatus, RedactionStatus: "body_excluded"}}
		}
		return out, transportFail("transport_send_failed", "")
	}
	unreachable := a.unreachable(kind)
	var typed seam.TypedError
	if errors.As(unreachable, &typed) {
		out.Failure = &typed
	}
	if retryStatus == "" {
		retryStatus = "transport_error:" + kind
	}
	out.Evidence = []seam.Evidence{{Source: "ollama.transport", ProviderStatus: retryStatus, RedactionStatus: "body_excluded"}}
	return out, unreachable
}
