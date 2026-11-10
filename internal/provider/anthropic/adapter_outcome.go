package anthropic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// preflightRefused keeps the encoder's named reason (image_too_large,
// invalid_tool_definition, ...) so the receipt's cause_reason and the user's
// sentence say exactly what was wrong. Only an unnamed encoder error falls back
// to request_encoding_failed.
func preflightRefused(log *slog.Logger, err error) (seam.DispatchOutcome, error) {
	started := false
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) {
		// Keep the encoder's position prefix ("turn 3 block 1: ") with the leaf's detail.
		detail := strings.TrimSuffix(err.Error(), refusal.Error()) + refusal.Detail
		named := &provider.RequestRefusal{Provider: "anthropic", Reason: refusal.Reason, Detail: detail}
		log.Info("anthropic request preflight refused", "receipt", true, "cause_type", "request_refused", "reason", refusal.Reason,
			"detail", detail, "provider_effect", false)
		return seam.DispatchOutcome{Started: &started}, named
	}
	log.Error("anthropic request preflight refused", "cause_type", "request_encoding_failed", "reason", "unnamed",
		"provider_effect", false, "effect", "request not sent; encoder defect", "error", err)
	return seam.DispatchOutcome{Started: &started}, &provider.RequestRefusal{Provider: "anthropic",
		Reason: "request_encoding_failed", Detail: "encode request body: " + err.Error()}
}

// sendFailed separates a send that provably never left this machine (DNS,
// refused connection, TLS handshake, no request headers written) from one
// that may have reached Anthropic. The first is a named connectivity failure;
// the second keeps the uncertain path so a paid request is never replayed.
func (a *Adapter) sendFailed(ctx context.Context, log *slog.Logger, sent sendResult, effectBoundaryReached bool) (seam.DispatchOutcome, error) {
	if kind, ok := transportNoSend(ctx, sent.err, sent.trace); ok {
		failure := noSendFailure(kind, a.transport.baseURL)
		started := false
		log.Warn("anthropic: request not sent; Anthropic unreachable", "effect", "turn failed; nothing reached Anthropic", "decision", "transport_failed_before_send",
			"cause_reason", kind, "effect_boundary_reached", effectBoundaryReached,
			"connection_obtained", sent.trace.gotConn.Load(), "err", sent.err)
		return seam.DispatchOutcome{Started: &started, Failure: &failure, TerminalEventType: seam.StreamMessageFailed,
			Evidence: []seam.Evidence{{Source: "anthropic.transport", ProviderStatus: "transport_error:" + kind,
				RedactionStatus: "body_excluded"}}}, failure
	}
	if ctx.Err() == context.Canceled {
		// Stop or shutdown cancelled the send; nothing failed.
		log.Info("anthropic: request cancelled before a response", "receipt", true,
			"effect_boundary_reached", effectBoundaryReached, "cause", "context_canceled")
	} else {
		log.Warn("anthropic: request send failed", "effect_boundary_reached", effectBoundaryReached, "effect", "turn failed; request may have reached Anthropic", "err", sent.err)
	}
	if !effectBoundaryReached {
		started := false
		return seam.DispatchOutcome{Started: &started}, sent.err
	}
	return seam.DispatchOutcome{}, sent.err
}

// httpFailed records the final non-2xx answer: the diagnostic ERROR line, the
// usage observation, and a named failure for the statuses whose cause Gormlin
// can state (400/402/409/413).
func httpFailed(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, sent sendResult) (seam.DispatchOutcome, error) {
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
	out := seam.DispatchOutcome{Evidence: []seam.Evidence{ev}}
	causeReason := ""
	if failure := namedHTTPFailure(status, perr, sent.wire, req.Binding.VendorModelID, sent.applied); failure != nil {
		out.Failure, causeReason = failure, failure.UnderlyingCause.Reason
	}
	level := httpResponseLevel(status)
	if pe, ok := perr.(*providerError); ok {
		if _, overflow := pe.contextOverflow(); overflow {
			level = slog.LevelInfo // classified below as a context overflow (INFO)
		}
	}
	log.Log(context.Background(), level, "anthropic: error response", "status", status, "request_id", ev.ProviderRequestID,
		"error_type", errorType, "request_fields", fields, "message_path", messagePath, "tool_path", toolPath,
		"tool_name", toolName, "tool_schema_cause", toolSchemaCause, "cause_reason", causeReason,
		"receipt", level == slog.LevelInfo, "cause", "provider_rejected_request", "effect", "reply_not_produced")
	if req.UsageObserver != nil {
		obsErr := req.UsageObserver.Observe(context.WithoutCancel(ctx), usageObservation(nil, nil, ev.ProviderRequestID, "http_error", time.Now()))
		perr = errors.Join(perr, obsErr)
	}
	if out.Failure == nil {
		// Unnamed here on purpose (e.g. "prompt is too long"): the shared
		// context-overflow classification decides, so compact-and-retry can act.
		return rejectedOutcome(log, req, ev, perr)
	}
	return out, perr
}

// decodeFailed names a reply that ended early or on an error event. A reply
// stopped by Anthropic (refusal, max_tokens, context window) is a WARN with its
// decision; a broken stream keeps the existing ERROR diagnostics.
func decodeFailed(log *slog.Logger, decodeCtx context.Context, out *seam.DispatchOutcome, err, observeErr error, wire []byte, requestID, purpose string) error {
	if failure := streamFailure(err, wireInt(wire, "max_tokens"), purpose); failure != nil {
		failure.UnderlyingCause.ProviderRequestID = requestID
		out.Failure = failure
		var stop *StopReasonError
		if errors.As(err, &stop) {
			if stop.Reason == "max_tokens" {
				out.StopReason = seam.StopReasonMaxTokens
			}
		}
		if errors.As(err, &stop) && observeErr == nil {
			log.Info("anthropic: reply ended early", "receipt", true, "decision", "reply_ended_early_failed",
				"cause_reason", failure.UnderlyingCause.Reason, "stop_reason", stop.Reason,
				"stop_category", stop.Category, "request_id", requestID, "purpose", purpose,
				"max_tokens_sent", wireInt(wire, "max_tokens"), "partial_reply_discarded", stop.Reason == "refusal")
			return errors.Join(fmt.Errorf("anthropic: decode stream: %w", err), observeErr)
		}
	}
	logStreamDecodeFailure(log, decodeCtx, err, observeErr)
	return errors.Join(fmt.Errorf("anthropic: decode stream: %w", err), observeErr)
}

// httpResponseLevel: only a 413 (oversized input shown in chat) is an INFO receipt.
// A 400, 409 or 422 usually means our request was malformed, a defect the
// operator must see; auth, billing, rate limit, 5xx and the rest are WARN too.
func httpResponseLevel(status int) slog.Level {
	switch status {
	case 413:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
