package openai

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The same history and tool-definition builder feeds both OpenAI endpoints.
// Only the provider wire shape changes at this edge.
func usesResponsesAPI(model string) bool {
	for _, prefix := range []string{"gpt-5.4", "gpt-5.5", "gpt-5.6", "gpt-6"} {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

// encodeResponsesRequestWith adds OpenAI-hosted tools (image_generation.go)
// after Gormlin's function tools.
func encodeResponsesRequestWith(chatRaw []byte, hosted []map[string]any) ([]byte, error) {
	var chat struct {
		Model               string        `json:"model"`
		Messages            []wireMessage `json:"messages"`
		Tools               []wireTool    `json:"tools"`
		Stream              bool          `json:"stream"`
		MaxCompletionTokens int           `json:"max_completion_tokens"`
		Temperature         *float64      `json:"temperature"`
		ReasoningEffort     string        `json:"reasoning_effort"`
	}
	if err := json.Unmarshal(chatRaw, &chat); err != nil {
		return nil, refuseDetail("request_encoding_failed", "decode prepared request: "+err.Error())
	}
	input := make([]any, 0, len(chat.Messages))
	for _, message := range chat.Messages {
		if hasAudioPart(message.Parts) {
			return nil, refuseDetail("file_type_unsupported", "audio_needs_chat_completions")
		}
		if len(message.ResponsesItems) > 0 {
			for _, item := range message.ResponsesItems {
				normalized, err := normalizeResponsesInputItem(item)
				if err != nil {
					return nil, err
				}
				input = append(input, normalized)
			}
			continue
		}
		switch message.Role {
		case "system", "user", "assistant":
			// An attached file rides as an ordered content part, so a message
			// carrying only a file is kept, not dropped as empty text.
			if hasAttachmentPart(message.Parts) {
				input = append(input, map[string]any{"role": message.Role, "content": responsesContent(message.Parts)})
			} else if message.Content != "" {
				input = append(input, map[string]any{"role": message.Role, "content": message.Content})
			}
			for _, call := range message.ToolCalls {
				input = append(input, map[string]any{"type": "function_call", "call_id": call.ID,
					"name": call.Function.Name, "arguments": call.Function.Arguments})
			}
		case "tool":
			var output any = message.Content
			if hasImagePart(message.Parts) {
				output = responsesContent(message.Parts)
			}
			input = append(input, map[string]any{"type": "function_call_output", "call_id": message.ToolCallID, "output": output})
		default:
			return nil, refuseDetail("unsupported_turn_role", "prepared role "+strconv.Quote(message.Role))
		}
	}
	body := map[string]any{"model": chat.Model, "input": input, "stream": chat.Stream, "store": false,
		"include": []string{"reasoning.encrypted_content"}}
	if chat.MaxCompletionTokens > 0 {
		body["max_output_tokens"] = chat.MaxCompletionTokens
	}
	// Responses omits displayable summaries unless explicitly requested.
	// Request the model's available summary without changing its default effort;
	// only add effort when the accepted turn contains an explicit native value.
	reasoning := map[string]string{"summary": "auto"}
	if chat.ReasoningEffort != "" {
		reasoning["effort"] = chat.ReasoningEffort
	}
	body["reasoning"] = reasoning
	// Sampling temperature is not available in reasoning mode. The shared
	// default is 1.0; omit it rather than rejecting an otherwise valid turn.
	if chat.Temperature != nil && temperatureAccepted(chat.ReasoningEffort) {
		body["temperature"] = *chat.Temperature
	}
	tools := make([]map[string]any, 0, len(chat.Tools)+len(hosted))
	for _, tool := range chat.Tools {
		tools = append(tools, map[string]any{"type": "function", "name": tool.Function.Name,
			"description": tool.Function.Description, "parameters": tool.Function.Parameters, "strict": false})
	}
	tools = append(tools, hosted...)
	if len(tools) > 0 {
		body["tools"] = tools
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if len(raw) > 32<<20 {
		return nil, refuse("request_size_exceeded")
	}
	return raw, nil
}

type responsesSummaryPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// encodeReasoningContinuation keeps only the provider's encrypted continuation
// value opaque. Summary text remains canonical content in ContentBlock.Data.
func encodeReasoningContinuation(block seam.ContentBlock) (json.RawMessage, error) {
	part := block.ProviderPart
	if block.Type != seam.ContentBlockReasoning || part == nil ||
		part.Format != seam.OpenAIEncryptedReasoningV1 || part.Signature == "" || len(part.Signature) > 256<<10 {
		return nil, refuse("invalid_reasoning_continuation")
	}
	summary := make([]responsesSummaryPart, 0)
	if len(block.Data) > 0 && (json.Unmarshal(block.Data, &summary) != nil || summary == nil) {
		return nil, refuse("invalid_reasoning_summary")
	}
	for _, item := range summary {
		if item.Type != "summary_text" || len(item.Text) > 256<<10 {
			return nil, refuse("invalid_reasoning_summary")
		}
	}
	wire := map[string]any{"type": "reasoning", "summary": summary, "encrypted_content": part.Signature}
	if block.ProviderItemID != "" {
		wire["id"] = block.ProviderItemID
	}
	raw, err := json.Marshal(wire)
	return raw, err
}

func validReasoningInputItem(raw []byte) bool {
	var item struct {
		Type             string                 `json:"type"`
		EncryptedContent string                 `json:"encrypted_content"`
		Summary          []responsesSummaryPart `json:"summary"`
	}
	if json.Unmarshal(raw, &item) != nil || item.Type != "reasoning" || item.EncryptedContent == "" || len(item.EncryptedContent) > 256<<10 {
		return false
	}
	for _, part := range item.Summary {
		if part.Type != "summary_text" || len(part.Text) > 256<<10 {
			return false
		}
	}
	return true
}

func encodeResponsesFunctionCall(call seam.ToolCall) (json.RawMessage, error) {
	if call.ID == "" || call.Name == "" || !jsonObject(call.Arguments) {
		return nil, refuse("invalid_tool_call_history")
	}
	wire := map[string]any{"type": "function_call", "call_id": call.ID,
		"name": call.Name, "arguments": string(call.Arguments)}
	return json.Marshal(wire)
}

func validResponsesInputItem(raw []byte) bool {
	var item struct {
		Type             string                 `json:"type"`
		ID               string                 `json:"id"`
		Status           string                 `json:"status"`
		Result           string                 `json:"result"`
		CallID           string                 `json:"call_id"`
		Name             string                 `json:"name"`
		Arguments        string                 `json:"arguments"`
		EncryptedContent string                 `json:"encrypted_content"`
		Summary          []responsesSummaryPart `json:"summary"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return false
	}
	switch item.Type {
	case "reasoning":
		return validReasoningInputItem(raw)
	case "function_call":
		return item.CallID != "" && item.Name != "" && jsonObject([]byte(item.Arguments))
	case "image_generation_call":
		return item.ID != "" && item.Status == "completed" && item.Result != ""
	default:
		return false
	}
}

func normalizeResponsesInputItem(raw []byte) (json.RawMessage, error) {
	if !validResponsesInputItem(raw) {
		return nil, refuse("invalid_history_item")
	}
	var item map[string]json.RawMessage
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, refuse("invalid_history_item")
	}
	if string(item["type"]) == `"reasoning"` {
		var summary []responsesSummaryPart
		if len(item["summary"]) == 0 || string(item["summary"]) == "null" {
			item["summary"] = json.RawMessage("[]")
		} else if json.Unmarshal(item["summary"], &summary) != nil {
			return nil, refuse("invalid_reasoning_summary")
		}
	}
	normalized, err := json.Marshal(item)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}
