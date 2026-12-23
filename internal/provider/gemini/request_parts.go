package gemini

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *requestBuilder) turn(role string, content seam.Content) error {
	if role != "user" && role != "model" {
		return refuseDetail("unsupported_turn_role", "turn role "+strconv.Quote(role))
	}
	current := wireContent{Role: role}
	var results, resultMedia []wirePart
	flush := func() {
		if len(current.Parts) > 0 {
			b.contents = append(b.contents, current)
		}
		current = wireContent{Role: role}
	}
	// Parallel function responses share one user turn. Media a tool returned
	// follows them in that same turn as inlineData parts, each after a caption
	// naming its tool and call (the call id, or the response's position when
	// the id is host-made and never sent), because a functionResponse itself
	// carries JSON only.
	flushResults := func() {
		if len(results) > 0 {
			parts := append(append([]wirePart(nil), results...), resultMedia...)
			b.contents = append(b.contents, wireContent{Role: "user", Parts: parts})
			results, resultMedia = nil, nil
		}
	}
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockToolResult {
			flush()
			part, media, err := b.toolResultPart(block, len(results)+1)
			if err != nil {
				return err
			}
			results = append(results, part)
			resultMedia = append(resultMedia, media...)
			continue
		}
		flushResults()
		if block.Type == seam.ContentBlockToolUse && role != "model" {
			return refuseDetail("invalid_tool_call_history", "tool call in a user-role turn")
		}
		parts, err := b.parts(role, block)
		if err != nil {
			return err
		}
		current.Parts = append(current.Parts, parts...)
	}
	flush()
	flushResults()
	b.flushPending() // earlier generated images held for a user-role content
	return nil
}

// parts encodes one canonical block. It may return no part: foreign provider
// state and unsigned thought summaries are not replayed (see signature).
func (b *requestBuilder) parts(role string, block seam.ContentBlock) ([]wirePart, error) {
	signature := b.signature(block)
	switch block.Type {
	case seam.ContentBlockText:
		if block.ToolCall != nil || block.ToolResult != nil {
			return nil, refuseDetail("invalid_text_block", "text block carries a tool call or result")
		}
		if block.Text == "" && signature == "" && block.ProviderPart != nil {
			// An empty text part that only carried another binding's signature
			// is a no-op on this wire; the journal keeps it.
			b.plan.projection.emptyCarriers++
			return nil, nil
		}
		return []wirePart{{Text: block.Text, textPresent: true, ThoughtSignature: signature}}, nil
	case seam.ContentBlockReasoning:
		if block.ToolCall != nil || block.ToolResult != nil {
			return nil, refuseDetail("invalid_history_item", "reasoning block carries a tool call or result")
		}
		if signature == "" {
			return nil, nil
		}
		return []wirePart{{Text: block.Text, Thought: true, ThoughtSignature: signature}}, nil
	case seam.ContentBlockToolUse:
		part, err := b.functionCall(block)
		part.ThoughtSignature = signature
		return []wirePart{part}, err
	case seam.ContentBlockImage, seam.ContentBlockAudio, seam.ContentBlockDocument, seam.ContentBlockResource:
		if role != "user" {
			if block.Type == seam.ContentBlockImage {
				// This binding's own signed image goes back as signed inlineData;
				// any other earlier image is a named note (request_model_images.go).
				return b.modelImage(block, signature), nil
			}
			b.plan.projection.modelMedia++
			return nil, nil
		}
		if block.Type != seam.ContentBlockImage && !hydrated(block.Data) {
			// Not hydrated (for example a forwarded resource that carries its own
			// text): the explicit text form keeps it visible to the model.
			return []wirePart{{Text: provider.ToolBlockText(block, nil), textPresent: true}}, nil
		}
		parts, _, err := b.mediaParts("user", block, b.current)
		if err == nil && len(parts) == 0 {
			parts = []wirePart{{Text: provider.ToolBlockText(block, nil), textPresent: true}}
		}
		return parts, err
	case seam.ContentBlockResourceLink, seam.ContentBlockOpaque:
		return []wirePart{{Text: provider.ToolBlockText(block, nil), textPresent: true}}, nil
	default:
		return nil, refuseDetail("unsupported_content_kind", "block type "+strconv.Quote(string(block.Type)))
	}
}

func (b *requestBuilder) functionCall(block seam.ContentBlock) (wirePart, error) {
	call := block.ToolCall
	if call == nil || !boundedToken(string(call.ID), 512) || !boundedToken(call.Name, 128) || !jsonObject(call.Arguments) {
		return wirePart{}, refuseDetail("invalid_tool_call_history", "tool call id, name or arguments are invalid")
	}
	if call.IDSource != "" && call.IDSource != seam.ToolCallIDProvider && call.IDSource != seam.ToolCallIDHost {
		return wirePart{}, refuse("unknown_tool_identity_source")
	}
	if _, ok := b.calls[call.ID]; ok {
		return wirePart{}, refuse("duplicate_tool_call_history")
	}
	b.calls[call.ID] = *call
	part := wirePart{FunctionCall: &wireFunctionCall{Name: call.Name, Args: append(json.RawMessage(nil), call.Arguments...)}}
	if call.IDSource != seam.ToolCallIDHost {
		part.FunctionCall.ID = string(call.ID)
	}
	return part, nil
}

func (b *requestBuilder) toolResultPart(block seam.ContentBlock, position int) (wirePart, []wirePart, error) {
	r := block.ToolResult
	if r == nil {
		return wirePart{}, nil, refuseDetail("invalid_tool_result_history", "tool result block has no result")
	}
	call, ok := b.calls[r.ToolCallID]
	if !ok {
		return wirePart{}, nil, refuse("tool_result_call_not_found")
	}
	b.answered++
	label := "call " + string(call.ID)
	if call.IDSource == seam.ToolCallIDHost {
		label = "function response " + strconv.Itoa(position) + " in this turn"
	}
	text, media := b.toolResultContent(*r, call.Name, label)
	response := map[string]any{"content": text}
	if r.IsError {
		response["is_error"] = true
	}
	part := wirePart{FunctionResponse: &wireFunctionResponse{Name: call.Name, Response: response}}
	if call.IDSource != seam.ToolCallIDHost {
		part.FunctionResponse.ID = string(call.ID)
	}
	return part, media, nil
}

// toolResultContent keeps the ordered text of a result and attaches each
// hydrated media block Gemini accepts. A block it cannot attach keeps the
// shared explicit "not attached as media" text, and the plan records why.
func (b *requestBuilder) toolResultContent(r seam.ToolResult, callName, callLabel string) (string, []wirePart) {
	texts := make([]string, 0, len(r.Content.Blocks)+1)
	var media []wirePart
	for _, block := range r.Content.Blocks {
		attachable := block.Type == seam.ContentBlockImage || block.Type == seam.ContentBlockAudio ||
			block.Type == seam.ContentBlockDocument || block.Type == seam.ContentBlockResource
		if attachable && len(block.Data) > 0 && hydrated(block.Data) {
			parts, caption, _ := b.mediaParts("tool_result", block, false)
			if len(parts) > 0 {
				parts[0].Text = "[Media returned by tool " + callName + ", " + callLabel + "] " + parts[0].Text
				media = append(media, parts...)
				texts = append(texts, caption)
				continue
			}
		} else if attachable && block.Size > 0 && !(block.Type == seam.ContentBlockResource && block.Text != "") {
			b.plan.media.withhold("tool_result", block, "not_hydrated_for_dispatch")
		}
		if text := provider.ToolBlockText(block, r.OriginalResult); text != "" {
			texts = append(texts, text)
		}
	}
	if supplement := provider.ToolResultSupplementWithErrorFlag(r.StructuredContent, r.Metadata, r.OriginalResult); supplement != "" {
		texts = append(texts, supplement)
	}
	return strings.Join(texts, "\n"), media
}

// hydrated reports whether Data is the host's transient base64 envelope
// rather than a block's own structured payload.
func hydrated(data json.RawMessage) bool {
	var probe struct {
		Encoding string `json:"encoding"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.Encoding == "base64"
}
