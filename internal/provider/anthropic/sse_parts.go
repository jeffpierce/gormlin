package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type assistantBindingKey struct{}
type assistantRouteModelKey struct{}

// WithAssistantBinding supplies the exact routed identity to one SSE decode.
// The codec is shared, so a mutable binding on SSECodec would cross requests.
func WithAssistantBinding(ctx context.Context, binding seam.BindingCoordinate) context.Context {
	return context.WithValue(ctx, assistantBindingKey{}, binding)
}

func withAssistantRouteModel(ctx context.Context, choice *seam.RouteModelCoordinate) context.Context {
	if choice == nil {
		return ctx
	}
	copyChoice := *choice
	return context.WithValue(ctx, assistantRouteModelKey{}, &copyChoice)
}

func routeModelFromContext(ctx context.Context) *seam.RouteModelCoordinate {
	choice, _ := ctx.Value(assistantRouteModelKey{}).(*seam.RouteModelCoordinate)
	return choice
}

func bindingFromContext(ctx context.Context) seam.BindingCoordinate {
	binding, _ := ctx.Value(assistantBindingKey{}).(seam.BindingCoordinate)
	return binding
}

func completeAssistantBinding(b seam.BindingCoordinate) bool {
	return b.AccountID != "" && b.RouteInstanceID != "" &&
		b.RouteTypeID != "" && b.VendorModelID != "" && b.ExecutionMode.Valid()
}

type assistantPart struct {
	index     int
	kind      string
	id        string
	text      strings.Builder
	signature string
	data      string
	closed    bool
}

type assistantParts struct {
	binding    seam.BindingCoordinate
	routeModel *seam.RouteModelCoordinate
	ordered    []*assistantPart
	canonical  *seam.Content
	bytes      int
}

func newAssistantParts(binding seam.BindingCoordinate, choice *seam.RouteModelCoordinate) assistantParts {
	return assistantParts{binding: binding, routeModel: choice}
}

func (s *assistantParts) start(index int, kind, text, thinking, signature, data, id string) error {
	if index != len(s.ordered) || len(s.ordered) >= 4096 {
		return fmt.Errorf("assistant content block order or count invalid at index %d", index)
	}
	switch kind {
	case "text", "thinking", "redacted_thinking", "tool_use":
	default:
		return fmt.Errorf("unsupported assistant content block type %q", kind)
	}
	if (kind == "thinking" || kind == "redacted_thinking") && !completeAssistantBinding(s.binding) {
		return fmt.Errorf("signed thinking has no exact routed binding")
	}
	if len(signature) > 256<<10 || len(data) > 256<<10 {
		return &StreamBoundError{Resource: "thinking_signature", Limit: 256 << 10}
	}
	if kind == "thinking" && thinking == "" {
		thinking = text
		text = ""
	}
	if err := s.reserveBytes(len(text) + len(thinking) + len(signature) + len(data)); err != nil {
		return err
	}
	p := &assistantPart{index: index, kind: kind, id: id, signature: signature, data: data}
	if kind == "text" {
		p.text.WriteString(text)
	}
	if kind == "thinking" {
		if thinking == "" {
			thinking = text
		}
		p.text.WriteString(thinking)
	}
	s.ordered = append(s.ordered, p)
	return nil
}

func (s *assistantParts) delta(index int, kind, text, thinking, signature string) error {
	if index < 0 || index >= len(s.ordered) || s.ordered[index].closed {
		return fmt.Errorf("delta references unopened or closed assistant block %d", index)
	}
	p := s.ordered[index]
	switch kind {
	case "text_delta":
		if p.kind != "text" {
			return fmt.Errorf("text delta on %s block", p.kind)
		}
		if err := s.reserveBytes(len(text)); err != nil {
			return err
		}
		p.text.WriteString(text)
	case "thinking_delta":
		if p.kind != "thinking" || p.signature != "" {
			return fmt.Errorf("thinking delta after signature or on %s block", p.kind)
		}
		if err := s.reserveBytes(len(thinking)); err != nil {
			return err
		}
		p.text.WriteString(thinking)
	case "signature_delta":
		if p.kind != "thinking" || p.signature != "" || signature == "" {
			return fmt.Errorf("invalid thinking signature delta")
		}
		if len(signature) > 256<<10 {
			return &StreamBoundError{Resource: "thinking_signature", Limit: 256 << 10}
		}
		if err := s.reserveBytes(len(signature)); err != nil {
			return err
		}
		p.signature = signature
	case "input_json_delta":
		if p.kind != "tool_use" {
			return fmt.Errorf("tool input delta on %s block", p.kind)
		}
	default:
		return fmt.Errorf("unsupported assistant delta type %q", kind)
	}
	return nil
}

func (s *assistantParts) stop(index int) error {
	if index < 0 || index >= len(s.ordered) || s.ordered[index].closed {
		return fmt.Errorf("stop references unopened or closed assistant block %d", index)
	}
	p := s.ordered[index]
	if p.kind == "thinking" && p.signature == "" {
		return fmt.Errorf("thinking block %d lacks signature", index)
	}
	if p.kind == "redacted_thinking" && p.data == "" {
		return fmt.Errorf("redacted thinking block %d lacks data", index)
	}
	p.closed = true
	return nil
}

func (s *assistantParts) finalize(calls []ToolCall) (*seam.Content, error) {
	byIndex := make(map[int]ToolCall, len(calls))
	for _, call := range calls {
		byIndex[call.Index] = call
	}
	content := &seam.Content{Blocks: make([]seam.ContentBlock, 0, len(s.ordered))}
	for _, p := range s.ordered {
		if !p.closed {
			return nil, fmt.Errorf("assistant block %d has no content_block_stop", p.index)
		}
		switch p.kind {
		case "text":
			content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: p.text.String()})
		case "thinking":
			content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: p.text.String(),
				ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Binding: s.binding, RouteModel: s.routeModel, Signature: p.signature}})
		case "redacted_thinking":
			content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockReasoning,
				ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicRedactedThinkingV1, Binding: s.binding, RouteModel: s.routeModel, Signature: p.data}})
		case "tool_use":
			call, ok := byIndex[p.index]
			if !ok || call.ID != p.id {
				return nil, fmt.Errorf("assistant tool block %d has no exact tool call", p.index)
			}
			content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockToolUse,
				ToolCall: &seam.ToolCall{ID: seam.OpaqueID(call.ID), Name: call.Name, Arguments: append(json.RawMessage(nil), call.Arguments...), Index: call.Index}})
		}
	}
	return content, nil
}

// stoppedText is the canonical content of a reply that Stop cut off: the text
// the operator already saw, in block order, so the next request replays it as
// the assistant turn. Unsigned thinking and unfinished tool calls cannot be
// replayed and are left out.
func (s *assistantParts) stoppedText() *seam.Content {
	content := &seam.Content{}
	for _, p := range s.ordered {
		if p.kind == "text" && p.text.Len() > 0 {
			content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: p.text.String()})
		}
	}
	if len(content.Blocks) == 0 {
		return nil
	}
	return content
}

func (s *streamState) handleContentBlockStop(data []byte) error {
	var p struct {
		Index int `json:"index"`
	}
	if err := decodeSSEPayload("content_block_stop", data, &p); err != nil {
		return err
	}
	if err := s.parts.stop(p.Index); err != nil {
		return &SSEError{Event: "content_block_stop", Cause: err}
	}
	return nil
}

func toolStartedData(id, name string, arguments json.RawMessage) json.RawMessage {
	payload := struct {
		ToolCallID string          `json:"tool_call_id"`
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
	}{id, name, append(json.RawMessage(nil), arguments...)}
	raw, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(`{"tool_call_id":"","name":"","arguments":{}}`)
	}
	return raw
}

func decodeSSEPayload(event string, data []byte, target any) error {
	if err := json.Unmarshal(data, target); err != nil {
		return &SSEError{Event: event, Cause: err}
	}
	return nil
}
