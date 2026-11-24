package appserver

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (e *CapturedAuthError) As(target any) bool {
	view, ok := target.(*seam.TypedError)
	if !ok || e == nil {
		return false
	}
	*view = e.typed()
	return true
}

func (e *CapturedAuthError) typed() seam.TypedError {
	cause, code := "auth_failed", int64(0)
	if e != nil {
		cause, code = e.Cause, e.Code
	}
	if !validAuthCause(cause) {
		cause = "auth_failed"
	}
	typedCode, phase, retry, presentation := seam.CodeAuthRejected, seam.PhaseProvider, seam.RetryExplicitPolicyOnly, seam.PresentationOperatorAttention
	fallback, resumption := seam.FallbackNever, seam.ResumptionNone
	message, source, causeMessage := "codex authentication gate failure", "provider.codex.auth", "bounded authentication failure"
	if cause == "closed" || cause == "process_closed" {
		typedCode, phase, retry = seam.CodeRouteUnavailable, seam.PhaseTransport, seam.RetryAfterUserAction
		resumption = seam.ResumptionManual
		message, source, causeMessage = "The Codex connection closed. Check the account status before trying again.", "provider.codex.protocol", "transport closure; authentication outcome unknown"
	}
	if cause == "invalid_context" {
		typedCode, phase, retry = seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever
		message, source, causeMessage = "Codex request context is missing", "provider.codex.protocol", "local request validation failure"
	}
	if cause == "method_refused" {
		// This is a local allowlist decision made before Conn.Do. It is not
		// evidence of remote authentication rejection or a paid turn.
		typedCode, phase, retry, presentation = seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, seam.PresentationPolicyHold
		message, source, causeMessage = "codex method is outside the authenticated transport allowlist", "provider.codex.auth", "local method admission refusal"
	}
	if cause == "canceled" || cause == "request_canceled" {
		typedCode, phase, retry, presentation = seam.CodeCancelled, seam.PhaseCancellation, seam.RetryNever, seam.PresentationUserAction
	}
	if cause == "turn_not_active" || cause == "turn_id_mismatch" || cause == "interrupt_invalid_request" {
		typedCode, phase, retry, presentation = seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryAfterUserAction, seam.PresentationOperatorAttention
		resumption = seam.ResumptionManual
		message, source, causeMessage = "Codex rejected the interruption. Check whether the selected turn is still running.", "provider.codex.protocol", "bounded turn interruption failure"
	}
	if cause == "context_compaction_request_rejected" {
		typedCode, phase, retry, presentation = seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryExplicitPolicyOnly, seam.PresentationOperatorAttention
		message, source, causeMessage = "Codex native context compaction request was refused by the app-server", "provider.codex.compaction", "bounded app-server compaction request refusal"
	}
	if cause == "request_rejected" {
		typedCode, phase, retry = seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryExplicitPolicyOnly
		message, source, causeMessage = "Codex app-server refused the request", "provider.codex.protocol", "bounded RPC refusal"
	}
	if cause == "request_capacity_unavailable" || cause == "request_protocol_failure" {
		typedCode, phase, retry = seam.CodeProtocolUnqualified, seam.PhaseTransport, seam.RetryCauseDependent
		message, source, causeMessage = "Codex request could not be completed", "provider.codex.protocol", "bounded request transport failure"
		if cause == "request_capacity_unavailable" {
			phase = seam.PhaseValidation
			retry = seam.RetryExplicitPolicyOnly
			message = "Codex request admission capacity is unavailable"
		}
	}
	if cause == "canceled" || cause == "request_canceled" {
		message, source, causeMessage = "Codex request was cancelled", "provider.codex.protocol", "request cancellation"
	}
	providerStatus := rpcStatus(code)
	if e != nil && validProviderStatus(e.ProviderStatus) {
		providerStatus = e.ProviderStatus
	}
	var causeChain []string
	if e != nil {
		for _, item := range e.CauseChain {
			if len(item) > 96 || item == "" || len(causeChain) >= 4 {
				continue
			}
			causeChain = append(causeChain, item)
		}
	}
	return seam.TypedError{
		Code: typedCode, Phase: phase, Retryability: retry,
		Fallback: fallback, Resumption: resumption,
		Presentation: presentation, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: source, Type: cause, Message: causeMessage, ProviderStatus: providerStatus, CauseChain: causeChain},
	}
}

func validProviderStatus(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, ch := range value {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != ':' && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

// Preserve errors.Is cancellation without exposing remote payloads.
func (e *CapturedAuthError) Unwrap() error {
	if e == nil {
		return nil
	}
	if e.requestErr != nil {
		return e.requestErr
	}
	if e.Cause == "request_canceled" || e.Cause == "canceled" {
		return context.Canceled
	}
	return nil
}
