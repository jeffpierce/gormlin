package anthropic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// preflightRefused keeps the encoder's named reason (image_too_large,
// invalid_tool_definition, ...) so the cause and the user's sentence say
// exactly what was wrong, and keeps the encoder's error beneath it. Only an
// unnamed encoder error falls back to request_encoding_failed.
func preflightRefused(unit *diag.Unit, err error) (seam.DispatchOutcome, error) {
	started := false
	unit.SetEffect(seam.EffectNone)
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) {
		// Keep the encoder's position prefix ("turn 3 block 1: ") with the leaf's detail.
		detail := strings.TrimSuffix(err.Error(), refusal.Error()) + refusal.Detail
		named := &provider.RequestRefusal{Provider: "anthropic", Reason: refusal.Reason, Detail: detail}
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetCause(seam.Cause{Source: "provider.anthropic", Type: "request_refused:" + refusal.Reason,
			Phase: seam.PhaseValidation, Detail: named.Error(), Chain: []string{err.Error()}})
		return seam.DispatchOutcome{Started: &started}, &preflightError{named: named, err: err}
	}
	// An unnamed encoder error is an encoder defect: the turn fails.
	named := &provider.RequestRefusal{Provider: "anthropic", Reason: "request_encoding_failed", Detail: "encode request body: " + err.Error()}
	unit.SetCause(seam.Cause{Source: "provider.anthropic", Type: "request_encoding_failed", Phase: seam.PhaseValidation,
		Detail: named.Error(), Chain: []string{err.Error()}})
	return seam.DispatchOutcome{Started: &started}, &preflightError{named: named, err: err}
}

// sendFailed separates a send that provably never left this machine (DNS,
// refused connection, TLS handshake, no request headers written) from one
// that may have reached Anthropic. The first is a named connectivity failure;
// the second keeps the uncertain path so a paid request is never replayed.
func (a *Adapter) sendFailed(ctx context.Context, unit *diag.Unit, sent sendResult, effectBoundaryReached bool) (seam.DispatchOutcome, error) {
	unit.Set("effect_boundary_reached", effectBoundaryReached)
	unit.Set("connection_obtained", sent.trace.gotConn.Load())
	if _, blocked := provider.ProviderDispatchBlocked(sent.err); blocked {
		// The callback returned before the HTTP client ran. Keep its local
		// error, even if a storage timeout resembles a connect failure.
		started := false
		return seam.DispatchOutcome{Started: &started}, sent.err
	}
	if kind, ok := transportNoSend(ctx, sent.err, sent.trace); ok {
		failure := noSendFailure(kind, a.transport.baseURL)
		started := false
		unit.SetEffect(seam.EffectNone)
		unit.Set("transport_kind", kind)
		setTypedCause(unit, failure, sent.err, seam.PhaseTransport)
		return seam.DispatchOutcome{Started: &started, Failure: &failure, TerminalEventType: seam.StreamMessageFailed,
			Evidence: []seam.Evidence{{Source: "anthropic.transport", ProviderStatus: "transport_error:" + kind,
				RedactionStatus: "body_excluded"}}}, failure
	}
	// A cancelled send (Stop, shutdown) ends cancelled from the error itself;
	// any other send error may have reached Anthropic, so its effect is unknown.
	if !effectBoundaryReached {
		started := false
		unit.SetEffect(seam.EffectNone)
		return seam.DispatchOutcome{Started: &started}, sent.err
	}
	unit.SetEffect(seam.EffectUnknown)
	return seam.DispatchOutcome{}, sent.err
}

// httpFailed records the final non-2xx answer: its diagnostic fields, the
// usage observation, and a named failure for the statuses whose cause Gormlin
// can state (400/402/409/413). A context overflow or a 413 is a refusal of
// this request; any other rejection fails the turn.
func httpFailed(ctx context.Context, unit *diag.Unit, req seam.DispatchRequest, sent sendResult) (seam.DispatchOutcome, error) {
	ev, perr := sent.ev, sent.perr
	status := 0
	errorType, fields, toolPath, messagePath := "unparsed", "unparsed", "absent", "absent"
	toolName, toolSchemaCause := "absent", "tool_definition_rejected"
	if providerErr, ok := perr.(*providerError); ok {
		status = providerErr.status
		errorType, fields = providerErr.diagnosticShape()
		toolPath, toolName, toolSchemaCause = providerErr.diagnosticToolFailure(sent.wire)
		messagePath = providerErr.diagnosticMessagePath()
	}
	out, classified := rejectedOutcome(unit, req, ev, perr)
	if failure := namedHTTPFailure(status, perr, sent.wire, req.Binding.VendorModelID, sent.applied); out.Failure == nil && failure != nil {
		out.Failure = failure
	}
	unit.Set("error_type", errorType)
	unit.Set("request_fields", fields)
	unit.Set("message_path", messagePath)
	unit.Set("tool_path", toolPath)
	unit.Set("tool_name", toolName)
	unit.Set("tool_schema_cause", toolSchemaCause)
	perr = classified
	var pe *providerError
	overflow := false
	if errors.As(perr, &pe) {
		_, overflow = pe.contextOverflow()
	}
	if overflow || status == 413 {
		unit.SetOutcome(seam.UnitOutcomeRefused)
	} else {
		unit.SetOutcome(seam.UnitOutcomeFailed)
	}
	var cause seam.Cause
	if out.Failure != nil {
		cause = typedCause(*out.Failure, perr, seam.PhaseProvider)
		setTypedCause(unit, *out.Failure, perr, seam.PhaseProvider)
	} else {
		cause = seam.Cause{Source: "anthropic.messages", Type: "provider_rejected_request:" + errorType, Phase: seam.PhaseProvider,
			Detail: fmt.Sprintf("HTTP %d", status), Chain: errorChain(perr)}
		unit.SetCause(cause)
	}
	if req.UsageObserver != nil {
		obsErr := req.UsageObserver.Observe(context.WithoutCancel(ctx), usageObservation(nil, nil, ev.ProviderRequestID, "http_error", time.Now()))
		noteUsageFailure(unit, cause, obsErr)
		perr = errors.Join(perr, obsErr)
	}
	return out, perr
}

func errorChain(err error) []string {
	if err == nil {
		return nil
	}
	return []string{err.Error()}
}

// decodeFailed names a reply that ended early or on an error event. A reply
// stopped by Anthropic (refusal, max_tokens, context window) carries its named
// cause; a mid-stream provider error event carries its typed failure (code,
// phase, retryability), not the raw SSE error; a broken stream keeps its own.
func decodeFailed(unit *diag.Unit, decodeCtx context.Context, out *seam.DispatchOutcome, err, observeErr error, wire []byte, requestID, purpose string) error {
	joined := errors.Join(fmt.Errorf("anthropic: decode stream: %w", err), observeErr)
	if failure := streamFailure(err, wireInt(wire, "max_tokens"), purpose); failure != nil {
		failure.UnderlyingCause.ProviderRequestID = requestID
		out.Failure = failure
		var stop *StopReasonError
		if errors.As(err, &stop) {
			if stop.Reason == "max_tokens" {
				out.StopReason = seam.StopReasonMaxTokens
			}
		}
		var sinkRefused *sinkRefusedFailure
		if errors.As(err, &stop) && observeErr == nil && !errors.As(err, &sinkRefused) {
			// Anthropic ended the reply: the request was answered, its reply refused.
			unit.SetOutcome(seam.UnitOutcomeRefused)
			unit.Set("stop_reason", stop.Reason)
			unit.Set("stop_category", stop.Category)
			unit.Set("max_tokens_sent", wireInt(wire, "max_tokens"))
			unit.Set("partial_reply_discarded", stop.Reason == "refusal")
			setTypedCause(unit, *failure, err, seam.PhaseStream)
			return joined
		}
	}
	noteStreamDecodeFailure(unit, decodeCtx, err, observeErr, out.Failure)
	return joined
}
