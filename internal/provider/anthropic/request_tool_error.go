package anthropic

import (
	"encoding/json"
	"regexp"
)

// errorResultImageNote stands in for an image in an error tool result.
const errorResultImageNote = "[image omitted: an error tool result is sent to Anthropic as text only]"

// textOnlyErrorResult rewrites the translated content of a tool result whose
// is_error is true so that it holds no image. Anthropic rejected the whole
// request (HTTP 400, request_fields=messages) when the one error result in the
// history carried a screenshot, and the turn is replayed on every later send,
// so the conversation never recovered (2026-11-09 19:08: a failed computer_use
// scroll, scroll_delta_out_of_range, returned its screenshot). Cost: the model
// does not see that image; the transcript keeps it.
func textOnlyErrorResult(content json.RawMessage) (json.RawMessage, error) {
	if len(content) > 0 && content[0] == '"' {
		return content, nil // translateToolResultContent's plain-string shape
	}
	var blocks []apiContentBlock
	if err := json.Unmarshal(content, &blocks); err != nil {
		return nil, refuseDetail("invalid_tool_result_history", "decode translated error tool result content: "+err.Error())
	}
	for i := range blocks {
		if blocks[i].Type == "image" {
			blocks[i] = apiContentBlock{Type: "text", Text: textPointer(errorResultImageNote)}
		}
	}
	return json.Marshal(blocks)
}

var messageErrorPath = regexp.MustCompile(`messages(?:\[\d+\]|\.\d+)(?:\.(?:[a-z_]+|\d+))*`)

// diagnosticMessagePath retains only the API field path of a rejected message
// (for example messages.58.content.0), never the provider's free-form message:
// the same rule as diagnosticToolPath.
func (e *providerError) diagnosticMessagePath() string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(e.bodyPrefix, &body) != nil {
		return "absent"
	}
	if path := messageErrorPath.FindString(body.Error.Message); path != "" {
		return path
	}
	return "absent"
}
