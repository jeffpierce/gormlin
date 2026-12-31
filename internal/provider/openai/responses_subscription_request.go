package openai

import (
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// encodeSubscriptionResponsesRequest accepts only fields supported by SIWC's
// direct Responses preview. All history is sent on every request. Host and
// agent text goes in developer messages: this route rejects the system role,
// and OpenAI never caches top-level instructions from GPT-6.2 on.
func encodeSubscriptionResponsesRequest(prepared []byte) ([]byte, error) {
	var chat struct {
		Model           string        `json:"model"`
		Messages        []wireMessage `json:"messages"`
		Tools           []wireTool    `json:"tools"`
		ReasoningEffort string        `json:"reasoning_effort"`
		PromptCacheKey  string        `json:"prompt_cache_key"`
	}
	if err := json.Unmarshal(prepared, &chat); err != nil {
		return nil, refuseDetail("request_encoding_failed", err.Error())
	}
	if chat.Model == "" {
		return nil, refuse("model_missing")
	}
	input := make([]any, 0, len(chat.Messages))
	for _, m := range chat.Messages {
		if hasAudioPart(m.Parts) {
			return nil, refuseDetail("file_type_unsupported", "audio_needs_chat_completions")
		}
		if len(m.ResponsesItems) > 0 {
			for _, raw := range m.ResponsesItems {
				var item struct{ Type, Name, CallID string }
				if err := json.Unmarshal(raw, &item); err != nil {
					return nil, refuse("invalid_history_item")
				}
				if item.Type != "reasoning" && item.Type != "function_call" {
					return nil, refuse("unsupported_history_item")
				}
				normalized, err := normalizeResponsesInputItem(raw)
				if err != nil {
					return nil, err
				}
				if item.Type == "function_call" {
					var call map[string]json.RawMessage
					if err := json.Unmarshal(normalized, &call); err != nil {
						return nil, err
					}
					call["namespace"] = json.RawMessage(`"gormlin"`)
					normalized, err = json.Marshal(call)
					if err != nil {
						return nil, err
					}
				}
				input = append(input, normalized)
			}
			continue
		}
		switch m.Role {
		case "system":
			if m.Content == "" || len(m.Parts) != 0 || len(m.ToolCalls) != 0 {
				return nil, refuse("invalid_instructions")
			}
			input = append(input, map[string]any{"role": "developer", "content": m.Content})
		case "user", "assistant", "developer":
			if len(m.ToolCalls) != 0 {
				return nil, refuse("invalid_tool_call_history")
			}
			if hasImagePart(m.Parts) || hasFilePart(m.Parts) {
				input = append(input, map[string]any{"role": m.Role, "content": responsesContent(m.Parts)})
			} else if m.Content != "" {
				input = append(input, map[string]any{"role": m.Role, "content": m.Content})
			}
		case "tool":
			if m.ToolCallID == "" {
				return nil, refuse("invalid_tool_result_history")
			}
			var output any = m.Content
			if hasImagePart(m.Parts) {
				output = responsesContent(m.Parts)
			}
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": output})
		default:
			return nil, refuseDetail("unsupported_turn_role", strconv.Quote(m.Role))
		}
	}
	body := map[string]any{"model": chat.Model, "input": input, "store": false, "stream": true}
	if chat.PromptCacheKey != "" {
		body["prompt_cache_key"] = chat.PromptCacheKey
	}
	if chat.ReasoningEffort != "" {
		body["reasoning"] = map[string]string{"effort": chat.ReasoningEffort, "summary": "auto"}
	}
	if len(chat.Tools) > 0 {
		functions := make([]map[string]any, 0, len(chat.Tools))
		for _, t := range chat.Tools {
			if t.Type != "function" || t.Function.Name == "" || !jsonObject(t.Function.Parameters) {
				return nil, refuse("invalid_tool_definition")
			}
			functions = append(functions, map[string]any{"type": "function", "name": t.Function.Name,
				"description": t.Function.Description, "parameters": t.Function.Parameters, "strict": false})
		}
		body["tools"] = []any{map[string]any{"type": "namespace", "name": "gormlin",
			"description": "Local tools available to this Gormlin conversation.", "tools": functions}}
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

var _ seam.ProviderAdapter = (*Adapter)(nil)
