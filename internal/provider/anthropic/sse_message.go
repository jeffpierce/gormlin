package anthropic

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *streamState) handleMessageStart(data []byte) error {
	var p struct {
		Message struct {
			ID                   string                `json:"id"`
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
	if p.Message.StopReason != nil {
		s.stopReason = *p.Message.StopReason
	}
	if err := s.mergeUsage(p.Message.Usage); err != nil {
		return &SSEError{Event: "message_start", Cause: err}
	}
	if err := s.observeUsage("usage_update"); err != nil {
		return err
	}
	s.log.InfoContext(s.ctx, "anthropic.sse.message_start", "provider_session", p.Message.ID, "usage", len(s.usageFacts) > 0)
	s.logInputTransformations(p.Message.InputTransformations)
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
	s.log.InfoContext(s.ctx, "anthropic.sse.message_delta", "stop_reason", s.stopReason, "stop_category", s.stopCategory, "usage", len(s.usageFacts) > 0)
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
	s.log.InfoContext(s.ctx, "anthropic.sse.receipt", "receipt", true,
		"terminal_event_type", string(s.terminalType), "stop_reason", s.stopReason,
		"tool_count", len(s.toolCalls), "usage", len(s.usageFacts) > 0)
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
	if err := s.emit(seam.StreamMessageFailed, nil, nil, cause); err != nil {
		return err
	}
	s.terminal, s.terminalType, s.terminalErr = true, seam.StreamMessageFailed, stop
	s.log.InfoContext(s.ctx, "anthropic.sse.receipt", "receipt", true,
		"terminal_event_type", string(s.terminalType), "stop_reason", s.stopReason,
		"stop_category", s.stopCategory, "decision", "reply_ended_early_failed",
		"usage", len(s.usageFacts) > 0)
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
	// Anthropic's free-form message can echo submitted content, so only its
	// documented type travels; the message length is logged for diagnosis.
	providerErr := &SSEProviderError{Type: boundedToken(p.Error.Type)}
	if providerErr.Type == "" {
		providerErr.Type = "error"
	}
	cause := &seam.UnderlyingCause{Source: "anthropic.messages", Type: providerErr.Type}
	// doc.go:9-10 requires an SSE error to be FAILED even after HTTP 200.
	if err := s.emit(seam.StreamMessageFailed, nil, nil, cause); err != nil {
		return err
	}
	s.terminal, s.terminalType = true, seam.StreamMessageFailed
	s.terminalErr = &SSEError{Event: "error", Cause: providerErr}
	s.log.WarnContext(s.ctx, "anthropic.sse.receipt", "receipt", true,
		"terminal_event_type", string(s.terminalType), "error_type", providerErr.Type,
		"provider_message_bytes", len(p.Error.Message), "effect", "turn failed with a provider error")
	return nil
}
