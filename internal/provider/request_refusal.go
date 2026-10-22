package provider

import "github.com/jeffpierce/gormlin/internal/seam"

// RequestRefusal is a local, pre-effect refusal to build a provider request.
// Reason is a closed, stable code (see internal/outcome/presentation_refusal.go
// for the user-visible sentence per code). Detail is optional diagnostic text
// for the error string only; it must never carry transcript or provider text.
type RequestRefusal struct {
	Provider string
	Reason   string
	Detail   string
}

// Refuse builds a refusal carrying only a reason code.
func Refuse(provider, reason string) error {
	return &RequestRefusal{Provider: provider, Reason: reason}
}

func (e *RequestRefusal) Error() string {
	if e.Detail != "" {
		return e.Provider + ": " + e.Reason + ": " + e.Detail
	}
	return e.Provider + ": " + e.Reason
}

// DispatchCause lets the message authority record the exact reason on the
// typed cause, the receipt log line, and the user-visible message.
func (e *RequestRefusal) DispatchCause() seam.UnderlyingCause {
	return seam.UnderlyingCause{Source: "provider." + e.Provider, Type: "request_refused",
		Reason: e.Reason, Message: e.Error()}
}
