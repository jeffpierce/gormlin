package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type canonicalToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
	Index     int
}

type canonicalToolResult struct {
	ToolCallID        string
	Content           json.RawMessage
	IsError           bool
	StructuredContent json.RawMessage
	Metadata          json.RawMessage
	OriginalResult    *seam.ToolResultArtifactRef
}

// translateContentBlock maps one canonical block to its Anthropic wire block.
// Tool calls and results are read through the seam's named fields when they
// exist; Data is retained only as the temporary compatibility representation
// for this clone before seam-toolcall lands.
//
// Ported from gormlin-app/internal/provider/anthropic/request/
// content_block_to_api.go, translate_user_message.go,
// translate_assistant_message.go, and translate_tool_message.go.
func translateContentBlock(block seam.ContentBlock, binding seam.BindingCoordinate) (apiContentBlock, error) {
	if block.ProviderPart != nil && block.Type != seam.ContentBlockReasoning {
		return apiContentBlock{}, refuseDetail("invalid_history_item", "provider continuation is attached to a non-thinking block")
	}
	switch block.Type {
	case seam.ContentBlockText:
		return apiContentBlock{Type: "text", Text: textPointer(block.Text)}, nil
	case seam.ContentBlockReasoning:
		return translateThinkingPart(block, binding)
	case seam.ContentBlockToolUse:
		call, err := readToolCall(block)
		if err != nil {
			return apiContentBlock{}, err
		}
		input, err := encodeToolUseInput(call.Arguments)
		if err != nil {
			return apiContentBlock{}, err
		}
		return apiContentBlock{Type: "tool_use", ID: call.ID, Name: call.Name, Input: input}, nil
	case seam.ContentBlockImage:
		return translateImageBlock(block)
	case seam.ContentBlockDocument:
		return translatePDFBlock(block)
	case seam.ContentBlockToolResult:
		result, err := readToolResult(block)
		if err != nil {
			return apiContentBlock{}, err
		}
		isError := result.IsError
		content := result.Content
		if supplement := provider.ToolResultSupplement(result.StructuredContent, result.Metadata, result.OriginalResult); supplement != "" {
			content, err = appendToolResultText(content, supplement)
			if err != nil {
				return apiContentBlock{}, err
			}
		}
		return apiContentBlock{
			Type: "tool_result", ToolUseID: result.ToolCallID,
			Content: content, IsError: &isError,
		}, nil
	default:
		return apiContentBlock{}, refuseDetail("unsupported_content_block", fmt.Sprintf("unsupported canonical content block type %q", block.Type))
	}
}

func readToolCall(block seam.ContentBlock) (canonicalToolCall, error) {
	raw, ok := canonicalField(block, "ToolCall", "ToolUse", "Call", "Data")
	if !ok {
		return canonicalToolCall{}, refuseDetail("invalid_tool_call_history", "tool_use block has no tool call payload")
	}
	raw = unwrapCanonicalPayload(raw, "tool_call", "tool_use", "call")
	var call struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Index     int             `json:"index"`
	}
	if err := json.Unmarshal(raw, &call); err != nil {
		return canonicalToolCall{}, refuseDetail("invalid_tool_call_history", "decode tool call: "+err.Error())
	}
	if len(call.Arguments) == 0 || bytes.Equal(call.Arguments, []byte("null")) {
		call.Arguments = call.Input
	}
	if call.ID == "" {
		return canonicalToolCall{}, refuseDetail("invalid_tool_call_history", "tool_use block has empty id")
	}
	if call.Name == "" {
		return canonicalToolCall{}, refuseDetail("invalid_tool_call_history", "tool_use block has empty name")
	}
	return canonicalToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments, Index: call.Index}, nil
}

func readToolResult(block seam.ContentBlock) (canonicalToolResult, error) {
	raw, ok := canonicalField(block, "ToolResult", "Result", "Data")
	if !ok {
		return canonicalToolResult{}, refuseDetail("invalid_tool_result_history", "tool_result block has no tool result payload")
	}
	raw = unwrapCanonicalPayload(raw, "tool_result", "result")
	var result struct {
		ToolCallID string                      `json:"tool_call_id"`
		ToolUseID  string                      `json:"tool_use_id"`
		Content    json.RawMessage             `json:"content"`
		IsError    bool                        `json:"is_error"`
		Structured json.RawMessage             `json:"structured_content"`
		Metadata   json.RawMessage             `json:"metadata"`
		Original   *seam.ToolResultArtifactRef `json:"original_result"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return canonicalToolResult{}, refuseDetail("invalid_tool_result_history", "decode tool result: "+err.Error())
	}
	if result.ToolCallID == "" {
		result.ToolCallID = result.ToolUseID
	}
	if result.ToolCallID == "" {
		return canonicalToolResult{}, refuseDetail("invalid_tool_result_history", "tool_result block has empty tool call id")
	}
	content, err := translateToolResultContent(result.Content)
	if err != nil {
		return canonicalToolResult{}, err
	}
	return canonicalToolResult{ToolCallID: result.ToolCallID, Content: content, IsError: result.IsError,
		StructuredContent: result.Structured, Metadata: result.Metadata, OriginalResult: result.Original}, nil
}

func appendToolResultText(raw json.RawMessage, text string) (json.RawMessage, error) {
	var blocks []apiContentBlock
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		blocks = append(blocks, apiContentBlock{Type: "text", Text: textPointer(plain)})
	} else if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, refuseDetail("invalid_tool_result_history", "decode translated tool result content: "+err.Error())
	}
	blocks = append(blocks, apiContentBlock{Type: "text", Text: textPointer(text)})
	return json.Marshal(blocks)
}

// translateToolResultContent preserves the old plain-string wire shape while
// carrying ordered text/image blocks when the canonical result is structured.
// An image must already be hydrated in ContentBlock.Data; a URI is never
// fetched or sent as if it were image data at this provider boundary.
func translateToolResultContent(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return json.RawMessage(`""`), nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return append(json.RawMessage(nil), raw...), nil
	}
	var content seam.Content
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil, refuseDetail("invalid_tool_result_history", "decode tool result content: "+err.Error())
	}
	blocks := make([]apiContentBlock, 0, len(content.Blocks))
	var textParts []string
	structured := false
	for i, block := range content.Blocks {
		switch block.Type {
		case seam.ContentBlockText, seam.ContentBlockReasoning:
			if block.Text == "" {
				continue
			}
			textParts = append(textParts, block.Text)
			if structured {
				blocks = append(blocks, apiContentBlock{Type: "text", Text: textPointer(block.Text)})
			}
		case seam.ContentBlockImage:
			if !structured {
				structured = true
				for _, part := range textParts {
					blocks = append(blocks, apiContentBlock{Type: "text", Text: textPointer(part)})
				}
			}
			image, err := translateImageBlock(block)
			if err != nil {
				return nil, fmt.Errorf("tool result content block %d: %w", i, err)
			}
			blocks = append(blocks, image)
		default:
			fallback := provider.ToolBlockText(block, nil)
			textParts = append(textParts, fallback)
			if structured {
				blocks = append(blocks, apiContentBlock{Type: "text", Text: textPointer(fallback)})
			}
		}
	}
	if !structured {
		return json.Marshal(strings.Join(textParts, "\n"))
	}
	return json.Marshal(blocks)
}

// encodeToolUseInput keeps Arguments as JSON rather than accidentally turning
// it into a base64 string or a quoted JSON string.
// Ported from gormlin-app/internal/provider/anthropic/request/
// encode_tool_use_input.go.
func encodeToolUseInput(arguments json.RawMessage) (json.RawMessage, error) {
	if len(arguments) == 0 || !json.Valid(arguments) {
		return nil, refuseDetail("invalid_tool_call_history", "tool_use arguments are not valid JSON")
	}
	var value any
	if err := json.Unmarshal(arguments, &value); err != nil {
		return nil, refuseDetail("invalid_tool_call_history", "decode tool_use arguments: "+err.Error())
	}
	compact := new(bytes.Buffer)
	if err := json.Compact(compact, arguments); err != nil {
		return nil, fmt.Errorf("compact tool_use arguments: %w", err)
	}
	return json.RawMessage(compact.Bytes()), nil
}

func translateTools(value any) ([]apiTool, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("anthropic request: marshal tools: %w", err)
	}
	var definitions []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	}
	if err := json.Unmarshal(raw, &definitions); err != nil {
		return nil, refuseDetail("invalid_tool_definition", "decode tools: "+err.Error())
	}
	tools := make([]apiTool, 0, len(definitions))
	for i, definition := range definitions {
		if definition.Name == "" {
			return nil, refuseDetail("invalid_tool_definition", fmt.Sprintf("tool %d has empty name", i))
		}
		if len(definition.InputSchema) == 0 || !json.Valid(definition.InputSchema) {
			return nil, refuseDetail("invalid_tool_definition", fmt.Sprintf("tool %q has invalid input schema", definition.Name))
		}
		tools = append(tools, apiTool{
			Name: definition.Name, Description: definition.Description,
			InputSchema: definition.InputSchema,
		})
	}
	return tools, nil
}

// canonicalField supports both the current clone's Data field and the
// sibling seam's pointer fields without importing a duplicate seam type.
func canonicalField(block seam.ContentBlock, names ...string) (json.RawMessage, bool) {
	value := reflect.ValueOf(block)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, false
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil, false
	}
	for _, name := range names {
		field := value.FieldByName(name)
		if !field.IsValid() || !field.CanInterface() {
			continue
		}
		if field.Kind() == reflect.Pointer && field.IsNil() {
			continue
		}
		raw, err := json.Marshal(field.Interface())
		if err != nil || len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			continue
		}
		return json.RawMessage(raw), true
	}
	return nil, false
}

func unwrapCanonicalPayload(raw json.RawMessage, names ...string) json.RawMessage {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return raw
	}
	for _, name := range names {
		if nested, ok := object[name]; ok {
			return nested
		}
	}
	return raw
}
