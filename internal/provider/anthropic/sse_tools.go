package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type toolAccumulator struct {
	index int
	id    string
	name  string
	input strings.Builder
}

func newToolAccumulator(index int, id, name string, initial json.RawMessage) (*toolAccumulator, error) {
	if !validToolIdentity(id) {
		return nil, fmt.Errorf("tool_use block at index %d has invalid provider id", index)
	}
	if !validToolIdentity(name) {
		return nil, fmt.Errorf("tool_use block at index %d has invalid tool name", index)
	}
	if len(initial) > maxAssistantBytes {
		return nil, &StreamBoundError{Resource: "tool_arguments", Limit: maxAssistantBytes}
	}
	initial = normalizeToolArguments(initial)
	if !json.Valid(initial) {
		return nil, fmt.Errorf("tool_use block at index %d has invalid initial arguments", index)
	}
	a := &toolAccumulator{index: index, id: id, name: name}
	if !bytes.Equal(initial, []byte("{}")) {
		a.input.Write(initial)
	}
	return a, nil
}
func (a *toolAccumulator) appendJSON(partial string) error {
	if len(partial) > maxAssistantBytes-a.input.Len() {
		return &StreamBoundError{Resource: "tool_arguments", Limit: maxAssistantBytes}
	}
	a.input.WriteString(partial)
	return nil
}
func (a *toolAccumulator) finalize() (ToolCall, error) {
	arguments := bytes.TrimSpace([]byte(a.input.String()))
	if len(arguments) == 0 {
		arguments = []byte("{}")
	}
	if !json.Valid(arguments) {
		return ToolCall{}, fmt.Errorf("tool_use block at index %d has incomplete or invalid arguments", a.index)
	}
	return ToolCall{ID: a.id, Name: a.name, Index: a.index, Arguments: append(json.RawMessage(nil), arguments...)}, nil
}

type toolAccumulatorSet struct {
	byIndex map[int]*toolAccumulator
	byID    map[string]struct{}
	ordered []*toolAccumulator
}

func newToolAccumulatorSet() toolAccumulatorSet {
	return toolAccumulatorSet{byIndex: make(map[int]*toolAccumulator), byID: make(map[string]struct{})}
}
func (s *toolAccumulatorSet) start(index int, id, name string, initial json.RawMessage) (*toolAccumulator, error) {
	if _, exists := s.byIndex[index]; exists {
		return nil, fmt.Errorf("duplicate content block index %d", index)
	}
	if _, exists := s.byID[id]; exists {
		return nil, fmt.Errorf("duplicate provider tool id")
	}
	a, err := newToolAccumulator(index, id, name, initial)
	if err != nil {
		return nil, err
	}
	s.byIndex[index], s.byID[id], s.ordered = a, struct{}{}, append(s.ordered, a)
	return a, nil
}
func (s *toolAccumulatorSet) append(index int, partial string) error {
	a, ok := s.byIndex[index]
	if !ok {
		return fmt.Errorf("input_json_delta references unknown content block index %d", index)
	}
	return a.appendJSON(partial)
}
func (s *toolAccumulatorSet) finalize() ([]ToolCall, error) {
	calls := make([]ToolCall, 0, len(s.ordered))
	for _, a := range s.ordered {
		call, err := a.finalize()
		if err != nil {
			return nil, err
		}
		calls = append(calls, call)
	}
	return calls, nil
}
func normalizeToolArguments(raw json.RawMessage) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return json.RawMessage("{}")
	}
	return append(json.RawMessage(nil), raw...)
}
func (s *streamState) handleEvent(name string, data []byte) error {
	switch name {
	case "ping":
		return nil
	case "message_start":
		return s.handleMessageStart(data)
	case "content_block_start":
		return s.handleContentBlockStart(data)
	case "content_block_delta":
		return s.handleContentBlockDelta(data)
	case "content_block_stop":
		return s.handleContentBlockStop(data)
	case "message_delta":
		return s.handleMessageDelta(data)
	case "message_stop":
		return s.handleMessageStop()
	case "error":
		return s.handleError(data)
	default:
		s.log.DebugContext(s.ctx, "anthropic.sse.ignored_event", "event", name)
		return nil
	}
}
func (s *streamState) handleContentBlockStart(data []byte) error {
	var p struct {
		Index        int `json:"index"`
		ContentBlock struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			Signature string          `json:"signature"`
			Data      string          `json:"data"`
			Input     json.RawMessage `json:"input"`
		} `json:"content_block"`
	}
	if err := decodeSSEPayload("content_block_start", data, &p); err != nil {
		return err
	}
	if err := s.parts.start(p.Index, p.ContentBlock.Type, p.ContentBlock.Text, p.ContentBlock.Thinking,
		p.ContentBlock.Signature, p.ContentBlock.Data, p.ContentBlock.ID); err != nil {
		return &SSEError{Event: "content_block_start", Cause: err}
	}
	switch p.ContentBlock.Type {
	case "text":
		return s.emitText(seam.StreamContentDelta, p.ContentBlock.Text)
	case "thinking":
		text := p.ContentBlock.Thinking
		if text == "" {
			text = p.ContentBlock.Text
		}
		return s.emitText(seam.StreamReasoningDelta, text)
	case "redacted_thinking":
		return nil
	case "tool_use":
		if err := s.parts.reserveBytes(len(p.ContentBlock.Input)); err != nil {
			return &SSEError{Event: "content_block_start", Cause: err}
		}
		a, err := s.tools.start(p.Index, p.ContentBlock.ID, p.ContentBlock.Name, p.ContentBlock.Input)
		if err != nil {
			return &SSEError{Event: "content_block_start", Cause: err}
		}
		id := a.id
		return s.emit(seam.StreamToolStarted, &seam.Content{Blocks: []seam.ContentBlock{{
			Type: seam.ContentBlockToolUse, Data: toolStartedData(a.id, a.name, normalizeToolArguments(p.ContentBlock.Input)),
		}}}, &id, nil)
	default:
		s.log.DebugContext(s.ctx, "anthropic.sse.ignored_content_block", "index", p.Index, "block_type", p.ContentBlock.Type)
		return nil
	}
}

func (s *streamState) handleContentBlockDelta(data []byte) error {
	var p struct {
		Index int `json:"index"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			Signature   string `json:"signature"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	}
	if err := decodeSSEPayload("content_block_delta", data, &p); err != nil {
		return err
	}
	if err := s.parts.delta(p.Index, p.Delta.Type, p.Delta.Text, p.Delta.Thinking, p.Delta.Signature); err != nil {
		return &SSEError{Event: "content_block_delta", Cause: err}
	}
	switch p.Delta.Type {
	case "text_delta":
		return s.emitText(seam.StreamContentDelta, p.Delta.Text)
	case "thinking_delta":
		return s.emitText(seam.StreamReasoningDelta, p.Delta.Thinking)
	case "signature_delta":
		return nil
	case "input_json_delta":
		if err := s.parts.reserveBytes(len(p.Delta.PartialJSON)); err != nil {
			return &SSEError{Event: "content_block_delta", Cause: err}
		}
		a := s.tools.byIndex[p.Index]
		replacesEmpty := a != nil && a.input.Len() == 0 && len(p.Delta.PartialJSON) > 0
		if err := s.tools.append(p.Index, p.Delta.PartialJSON); err != nil {
			return &SSEError{Event: "content_block_delta", Cause: err}
		}
		if observer, ok := s.sink.(seam.StreamToolArgumentObserver); ok {
			count := int64(len(p.Delta.PartialJSON))
			if replacesEmpty {
				count -= 2 // The start event counted the replaced "{}" placeholder.
			}
			observer.ObserveStreamToolArgumentBytes(count)
		}
	default:
		s.log.DebugContext(s.ctx, "anthropic.sse.ignored_delta", "index", p.Index, "delta_type", p.Delta.Type)
	}
	return nil
}
