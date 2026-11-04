package openai

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuse names a local pre-effect refusal with its stable reason code. The code
// reaches the receipt log (cause_reason) and the user-visible sentence.
func refuse(reason string) error { return provider.Refuse("openai", reason) }

// refuseDetail adds Gormlin-authored diagnostic detail (sizes, media types,
// roles; never transcript or provider text) for the preflight warning log.
func refuseDetail(reason, detail string) error {
	return &provider.RequestRefusal{Provider: "openai", Reason: reason, Detail: detail}
}

// DispatchCause names the malformed local setting without echoing its value.
func (e *UnsupportedSelectionError) DispatchCause() seam.UnderlyingCause {
	return seam.UnderlyingCause{Source: "provider.openai", Type: "request_refused",
		Reason: "invalid_request_setting", Message: "openai: invalid " + e.Parameter}
}

// requireAllCallsAnswered refuses a history that still has a tool call with no
// result: both OpenAI endpoints reject it. The host normally closes such calls
// before dispatch (seam.CloseOrphanedToolCalls); this names the failure if one
// slips through.
func (b *requestBuilder) requireAllCallsAnswered() error {
	for id := range b.calls {
		if !b.answered[id] {
			return refuse("tool_call_without_result")
		}
	}
	return nil
}

// logPreflightRefusal is the adapter's own record of a local refusal: the
// receipt carries only the reason code, so the detail lives here. Warn level,
// so it is present without --debug.
func (a *Adapter) logPreflightRefusal(err error) {
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) {
		a.log.Info("openai request preflight refused", "receipt", true, "reason", refusal.Reason,
			"detail", refusal.Detail, "provider_effect", false)
		return
	}
	a.log.Error("openai request preflight refused", "reason", "unnamed", "error", err.Error(), "provider_effect", false, "effect", "request not sent; encoder defect")
}
