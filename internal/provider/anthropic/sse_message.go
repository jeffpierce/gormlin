package anthropic

import (
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *streamState) handleMessageStart(data []byte) error {
	var p struct {
		Message struct {
			ID                   string                `json:"id"`
			Model                string                `json:"model"`
			StopReason           *string               `json:"stop_reason"`
			Usage                json.RawMessage       `json:"usage"`
			InputTransformations []inputTransformation `json:"input_transformations"`
		} `json:"message"`
	}
	if err := decodeSSEPayload("message_start", data, &p); err != nil {
		return err
	}
	if p.Message.ID != "" {
		s.message = seam.OpaqueID(p.Message.ID)
		s.providerSession = &seam.ProviderSession{ProviderSessionID: p.Message.ID}
	}
	s.servedModel = servedModelName(p.Message.Model)
	if p.Message.StopReason != nil {
		s.stopReason = *p.Message.StopReason
	}
	if err := s.mergeUsage(p.Message.Usage); err != nil {
		return &SSEError{Event: "message_start", Cause: err}
	}
	if err := s.observeUsage("usage_update"); err != nil {
		return err
	}
	s.unit.Set("sse.provider_session", p.Message.ID)
	s.noteInputTransformations(p.Message.InputTransformations)
	return nil
}

func (s *streamState) handleMessageDelta(data []byte) error {
	var p struct {
		Delta struct {
			StopReason  *string `json:"stop_reason"`
			StopDetails *struct {
				Type     string  `json:"type"`
				Category *string `json:"category"`
			} `json:"stop_details"`
		} `json:"delta"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := decodeSSEPayload("message_delta", data, &p); err != nil {
		return err
	}
	if p.Delta.StopReason != nil {
		s.stopReason = *p.Delta.StopReason
	}
	if d := p.Delta.StopDetails; d != nil && d.Category != nil {
		// The category is Anthropic's own closed-style token (cyber, bio, ...);
		// the free-form explanation is never read.
		s.stopCategory = boundedToken(*d.Category)
	}
	if err := s.mergeUsage(p.Usage); err != nil {
		return &SSEError{Event: "message_delta", Cause: err}
	}
	if err := s.observeUsage("usage_update"); err != nil {
		return err
	}
	return nil
}

func (s *streamState) handleMessageStop() error {
	if earlyStopReason(s.stopReason) {
		return s.failEarlyStop()
	}
	calls, err := s.tools.finalize()
	if err != nil {
		return &SSEError{Event: "message_stop", Cause: err}
	}
	content, err := s.parts.finalize(calls)
	if err != nil {
		return &SSEError{Event: "message_stop", Cause: err}
	}
	s.parts.canonical = content
	s.toolCalls = calls
	if err := s.emit(seam.StreamMessageCompleted, nil, nil, nil); err != nil {
		return err
	}
	s.terminal, s.terminalType = true, seam.StreamMessageCompleted
	s.unit.Set("sse.usage_reported", len(s.usageFacts) > 0)
	return nil
}

// failEarlyStop ends a reply Anthropic stopped before it was finished (safety
// refusal, max_tokens, context window) as a named failure instead of an
// ordinary completion: the text already streamed is incomplete, and a refused
// reply is one the API says to discard. Canonical assistant content is not
// finalized, so no incomplete tool call is retained as if it were issued.
func (s *streamState) failEarlyStop() error {
	stop := &StopReasonError{Reason: s.stopReason, Category: s.stopCategory}
	cause := &seam.UnderlyingCause{Source: "anthropic.messages", Type: "stop_reason", Reason: s.stopReason}
	if s.stopCategory != "" {
		cause.Message = "category=" + s.stopCategory
	}
	s.unit.Set("sse.usage_reported", len(s.usageFacts) > 0)
	if err := s.emit(seam.StreamMessageFailed, nil, nil, cause); err != nil {
		// The sink refused the failure event: the stop Anthropic named stays
		// beside the sink's error, so the attempt keeps its typed failure.
		return errors.Join(stop, &sinkRefusedFailure{err: err})
	}
	s.terminal, s.terminalType, s.terminalErr = true, seam.StreamMessageFailed, stop
	return nil
}

func (s *streamState) handleError(data []byte) error {
	var p struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := decodeSSEPayload("error", data, &p); err != nil {
		return err
	}
	// Anthropic's free-form message can echo submitted content, so only a
	// documented error type travels (provider.KnownErrorToken: any other value
	// is "unrecognized"); the message length is recorded for diagnosis.
	providerErr := &SSEProviderError{Type: provider.KnownErrorToken(boundedToken(p.Error.Type))}
	if providerErr.Type == "" {
		providerErr.Type = "error"
	}
	terminalErr := &SSEError{Event: "error", Cause: providerErr}
	s.unit.Set("sse.provider_error_type", providerErr.Type)
	s.unit.Set("sse.provider_message_bytes", len(p.Error.Message))
	cause := &seam.UnderlyingCause{Source: "anthropic.messages", Type: providerErr.Type}
	// doc.go:9-10 requires an SSE error to be FAILED even after HTTP 200.
	if err := s.emit(seam.StreamMessageFailed, nil, nil, cause); err != nil {
		// The sink refused the failure event: the provider's error stays beside
		// the sink's, so the attempt keeps the typed mid-stream failure (its code,
		// phase and retryability) rather than only the sink error.
		return errors.Join(terminalErr, &sinkRefusedFailure{err: err})
	}
	s.terminal, s.terminalType, s.terminalErr = true, seam.StreamMessageFailed, terminalErr
	return nil
}

// sinkRefusedFailure is the sink's error when it refused the failure event an
// Anthropic stop or error frame produced. It travels beside that stop or error,
// so the attempt keeps the provider's typed failure and is not read as a reply
// Anthropic refused cleanly.
type sinkRefusedFailure struct{ err error }

func (e *sinkRefusedFailure) Error() string {
	return "stream sink refused message.failed: " + e.err.Error()
}
func (e *sinkRefusedFailure) Unwrap() error { return e.err }
