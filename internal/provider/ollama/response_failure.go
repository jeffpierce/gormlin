package ollama

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/diag"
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
	// DoneReason is the final frame's done_reason as Ollama sent it, kept only
	// when Gormlin refuses the value. It is logged and worded only through
	// boundedDoneReason (stream_observation.go), so an odd value never carries
	// unbounded or non-token text into the log or the cause.
	DoneReason string
	// DoneReasonKind says how done_reason was decoded: string, null, absent.
	DoneReasonKind string
}

func responseFail(reason string) error { return &ResponseError{Reason: reason} }

// unsupportedDoneReason refuses a final frame whose done_reason Gormlin does
// not accept, keeping the value Ollama sent so the WARN and the cause can name
// it.
func unsupportedDoneReason(doneReason, kind string) error {
	return &ResponseError{Reason: "unsupported_done_reason", DoneReason: doneReason, DoneReasonKind: kind}
}

// toolCallsDoneWithoutCalls refuses a final frame that says done_reason
// "tool_calls" while the turn carried no tool call at all: the claim
// contradicts the answer, and completing it would be an empty success.
func toolCallsDoneWithoutCalls(doneReason, kind string) error {
	return &ResponseError{Reason: "tool_calls_done_without_calls", DoneReason: doneReason, DoneReasonKind: kind}
}

// namesDoneReason reports whether the failure is about the final frame's
// done_reason, so the WARN and the cause keep the bounded value.
func (e *ResponseError) namesDoneReason() bool {
	return e.Reason == "unsupported_done_reason" || e.Reason == "tool_calls_done_without_calls"
}

func (e *ResponseError) Error() string { return "ollama: " + e.Reason }

// DispatchCause names the response failure itself for the message authority.
// durableDetail is the event's wording, which never quotes Ollama's text.
func (e *ResponseError) DispatchCause() seam.UnderlyingCause {
	message := "Ollama answered, but Gormlin could not accept its response (" + e.Reason + ")."
	if e.Reason == "unsupported_done_reason" {
		message = e.doneReasonMessage()
	}
	if e.Reason == "tool_calls_done_without_calls" {
		// The literal is Gormlin's own accepted token, never provider text.
		message = "Ollama ended the answer with done_reason \"tool_calls\", but the turn carried no tool call. The turn did not complete."
	}
	if e.ProviderMessage != "" {
		message = "Ollama reported an error during its answer: " + e.ProviderMessage
	}
	return seam.UnderlyingCause{Source: "provider.ollama", Type: e.Reason, Reason: e.Reason, Message: message}
}

// durableDetail is the event's wording of the failure: Ollama's own text is
// replaced by its classified reason.
func (e *ResponseError) durableDetail() string {
	if e.ProviderMessage != "" {
		return "Ollama reported an error during its answer (" + e.Reason + ")."
	}
	return e.DispatchCause().Message
}

// doneReasonMessage names the value Ollama ended the answer with. A value
// boundedDoneReason omits is described, never quoted.
func (e *ResponseError) doneReasonMessage() string {
	value, omitted, _ := boundedDoneReason(e.DoneReason)
	if omitted {
		return "Ollama ended the answer with an unrecognized done_reason value, which Gormlin does not recognize and does not record because it is too long or not plain text. The turn did not complete."
	}
	return fmt.Sprintf("Ollama ended the answer with done_reason %q, which Gormlin does not recognize. The turn did not complete.", value)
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

// noteResponseFailure records why a 200 answer was not accepted: the
// classified reason and the length of Ollama's own text, never the text,
// which can echo the prompt.
func noteResponseFailure(u *diag.Unit, err error) {
	var response *ResponseError
	if !errors.As(err, &response) {
		return
	}
	setCause(u, err, seam.PhaseStream)
	u.Set("response_failure", response.Reason)
	if response.namesDoneReason() {
		value, omitted, length := boundedDoneReason(response.DoneReason)
		note(u, "", "done_reason_kind", response.DoneReasonKind, "done_reason", value,
			"done_reason_value_omitted", omitted, "done_reason_bytes", length)
	}
	if response.ProviderMessage != "" {
		u.Set("provider_message_bytes", len(response.ProviderMessage))
	}
}
