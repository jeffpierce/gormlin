package ollama

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResponseError is a definite failure observed after Ollama answered HTTP 200:
// an error object inside the stream (a runner crash, out of memory, an
// upstream cloud error after output began), or a frame the adapter refuses.
// Ollama did answer, so it is neither a pre-send refusal nor a lost stream;
// the turn is recorded as failed with this reason, not as uncertain.
type ResponseError struct {
	Reason string
	// ProviderMessage is Ollama's sanitized one-line reason (stream errors).
	ProviderMessage string
}

func responseFail(reason string) error { return &ResponseError{Reason: reason} }

func (e *ResponseError) Error() string { return "ollama: " + e.Reason }

// DispatchCause names the response failure itself. Ollama's own reason is kept
// on the cause (Cause detail) and in the "ollama response failed" log line.
func (e *ResponseError) DispatchCause() seam.UnderlyingCause {
	message := "Ollama answered, but Gormlin could not accept its response (" + e.Reason + ")."
	if e.ProviderMessage != "" {
		message = "Ollama reported an error during its answer: " + e.ProviderMessage
	}
	return seam.UnderlyingCause{Source: "provider.ollama", Type: e.Reason, Reason: e.Reason, Message: message}
}

// streamError classifies an "error" object Ollama sent inside a 200 stream.
func streamError(message string) *ResponseError {
	sanitized := sanitizeProviderMessage(message)
	reason := classifyProviderMessage(sanitized)
	if reason == "provider_rejected" || sanitized == "" {
		reason = "stream_provider_error"
	}
	return &ResponseError{Reason: reason, ProviderMessage: sanitized}
}

// finishResponseFailure frames a definite response failure as a failed
// terminal so the message authority classifies it from Ollama's answer
// instead of as a stream that ended without one.
func (d *decoder) finishResponseFailure(err error) error {
	var response *ResponseError
	if !errors.As(err, &response) || d.out.TerminalEventType != "" {
		return err
	}
	if emitErr := d.emit(seam.StreamMessageFailed, nil, nil); emitErr != nil {
		return errors.Join(err, emitErr)
	}
	d.out.TerminalEventType, d.out.StopReason = seam.StreamMessageFailed, seam.StopReasonError
	return err
}

// logResponseFailure records why a 200 answer was not accepted. Ollama's
// sanitized reason is logged so a runner crash is diagnosable without the
// Ollama server log.
func logResponseFailure(log *slog.Logger, err error) {
	var response *ResponseError
	if !errors.As(err, &response) {
		return
	}
	attrs := []any{"reason", response.Reason, "request_sent", true, "provider_answered", true}
	if response.ProviderMessage != "" {
		attrs = append(attrs, "provider_message", response.ProviderMessage)
	}
	log.Warn("ollama response failed", append(attrs, "effect", "turn failed; Ollama answered but the reply was not usable")...)
}
