package ollama

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Error contains an adapter-owned code, never raw provider error/body text.
// Kind names the connection failure class (transport_kind.go) when Transport
// is set. typed, when present, is the operator-facing presentation of a
// definite pre-send refusal (preflight_refusal.go): errors.As exposes it so
// the message authority shows that named sentence instead of a generic one.
type Error struct {
	Reason    string
	Transport bool
	Kind      string
	typed     *seam.TypedError
	// notRunning: the local Ollama is not running (ollamalocal.Check).
	notRunning bool
}

// Is makes ollamalocal.Is true for a notRunning error.
func (e *Error) Is(target error) bool { return e.notRunning && target == diag.ErrNoticed }

func (e *Error) Error() string { return "ollama: " + e.Reason }

// As lets errors.As(err, *seam.TypedError) find a refusal's own presentation.
func (e *Error) As(target any) bool {
	t, ok := target.(*seam.TypedError)
	if !ok || e.typed == nil {
		return false
	}
	*t = *e.typed
	return true
}

// DispatchCause records the adapter's closed reason code on the typed cause so
// the receipt log (cause_reason) and the user-visible sentence can name it.
func (e *Error) DispatchCause() seam.UnderlyingCause {
	cause := seam.UnderlyingCause{Source: "provider.ollama", Type: "request_refused", Reason: e.Reason, Message: e.Error()}
	switch {
	case e.Transport && e.Kind != "":
		// The connection never opened: nothing reached Ollama.
		cause.Type, cause.Message = "transport_unreachable", e.Error()+" ("+e.Kind+")"
	case e.Transport:
		// A send or read failed on an open connection; not a refusal.
		cause.Type = "transport_failed"
	}
	return cause
}

func fail(reason string) error { return &Error{Reason: reason} }

// transportFail names a metadata or send failure on the connection itself.
// kind is "" when the failure may have happened after the request was written.
func transportFail(reason, kind string) error {
	return &Error{Reason: reason, Transport: true, Kind: kind}
}

// preflightFail retains the fact that a local metadata dial failed without
// exposing the lower-level cause. The caller can then classify the rejected
// turn as a definite no-effect route failure.
func preflightFail(reason string, cause error) error {
	var e *Error
	if errors.As(cause, &e) && e.Transport {
		return &Error{Reason: reason, Transport: true, Kind: e.Kind}
	}
	return &Error{Reason: reason}
}

func isTransportFailure(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Transport
}

// unreachableKind reports the dial-phase kind of a metadata failure: the
// connection to Ollama (or its DNS lookup) never completed, so no request
// byte reached it. "" means the failure is not proven to be pre-connection.
func unreachableKind(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Transport {
		return e.Kind
	}
	return ""
}
