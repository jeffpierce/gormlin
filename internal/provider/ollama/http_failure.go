package ollama

import (
	"context"
	"errors"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// httpFailure records Ollama's non-2xx answer to /api/chat. The event keeps
// the classified code and the length of Ollama's reason, never its text: a
// reason can echo the prompt. The classified code picks the operator sentence
// (internal/outcome/presentation_ollama.go).
func (a *Adapter) httpFailure(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink,
	resp *http.Response, out seam.DispatchOutcome, plan *requestPlan) (seam.DispatchOutcome, error) {
	requestID := out.Evidence[0].ProviderRequestID
	providerErr := chatHTTPError(resp.StatusCode, resp.Body, a.binding.VendorModelID)
	providerErr.ProviderErrorCode = imageRejectionCode(providerErr.ProviderErrorCode, req)
	unit := diag.UnitFrom(ctx)
	unit.Set("error_code", providerErr.ProviderErrorCode)
	unit.Set("provider_message_bytes", len(providerErr.ProviderMessage))
	if resp.StatusCode == http.StatusRequestEntityTooLarge || providerErr.ProviderErrorCode == contextLengthExceeded {
		// Oversized input, shown to the operator in chat: Ollama refused it.
		unit.SetOutcome(seam.UnitOutcomeRefused)
	} else {
		unit.SetOutcome(seam.UnitOutcomeFailed)
	}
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
	// The cause is Ollama's rejection; a failed sink write or usage write stays
	// in its chain (both are Gormlin's own text).
	setCause(unit, errors.Join(providerErr, emitErr, observeErr), seam.PhaseProvider)
	if providerErr.ProviderErrorCode == contextLengthExceeded {
		return a.overflowOutcome(ctx, req, out, errors.Join(providerErr, emitErr, observeErr), plan.window)
	}
	return out, errors.Join(providerErr, emitErr, observeErr)
}

// sendFailure handles a client.Do failure after the effect marker. A
// connection that never opened carries its own definite failure: nothing was
// written, so the turn is a route failure, not an uncertain one.
//
// The returned error keeps its adapter code; the attempt's event keeps the
// connection error itself in its cause chain.
func (a *Adapter) sendFailure(unit *diag.Unit, out seam.DispatchOutcome, sendErr error) (seam.DispatchOutcome, error) {
	sendErr = ollamalocal.Check(a.base, sendErr)
	kind := dialFailureKind(sendErr)
	retryStatus := provider.TransportFailureStatus(sendErr)
	written := "unobserved"
	if kind != "" {
		written = "no"
		unit.SetEffect(seam.EffectNone)
	}
	unit.Set("transport_kind", kind)
	unit.Set("request_written", written)
	unit.SetCause(seam.Cause{Source: "provider.ollama", Type: "transport_send_failed", Phase: seam.PhaseTransport,
		Detail: sendErr.Error()})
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
