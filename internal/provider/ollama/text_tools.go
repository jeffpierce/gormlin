package ollama

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The text tool protocol gives a model that does not advertise Ollama's
// native "tools" capability the same host tools: their definitions travel in
// a system message, the model writes calls as tagged JSON in its answer, and
// results come back as tagged user messages. Ollama itself refuses a native
// tools array for such a model, which used to leave agents unable to act.
const (
	textToolOpen  = "<tool_call>"
	textToolClose = "</tool_call>"
)

func textToolInstructions(definitions []seam.ToolDefinition) (string, error) {
	type tool struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	}
	list := make([]tool, 0, len(definitions))
	for _, d := range definitions {
		list = append(list, tool{Name: d.Name, Description: d.Description, Parameters: d.InputSchema})
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return "", fail("request_encoding_failed")
	}
	return "You can use tools. To call one, write exactly this, with nothing else inside the tags:\n" +
		textToolOpen + "\n{\"name\": \"TOOL_NAME\", \"arguments\": {...}}\n" + textToolClose + "\n" +
		"Write one block per call, without a code fence. arguments must be a JSON object matching the tool's parameters. " +
		"After your tool calls, stop and wait: each result comes back to you in a <tool_result> block. " +
		"When a result has come back, use it to answer; call a tool again only if you still need something it did not give you. " +
		"Never write a <tool_result> yourself, and never say you used a tool unless its result has come back.\n\n" +
		"Available tools (JSON):\n" + string(raw), nil
}

// textToolCall replays an earlier call in the same form the model writes.
func textToolCall(call seam.ToolCall) string {
	raw, _ := json.Marshal(struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}{call.Name, call.Arguments})
	return "\n" + textToolOpen + "\n" + string(raw) + "\n" + textToolClose + "\n"
}

// textToolResult returns a host tool result in the user turn that follows the
// call. The lead line keeps a model from reading it as a new user request.
func textToolResult(name, text string) string {
	return "Result of your " + name + " tool call (from Gormlin, not the user). Use it to continue your answer.\n" +
		"<tool_result name=\"" + name + "\">\n" + text + "\n</tool_result>"
}

// parseTextToolCall reads {"name": ..., "arguments": {...}}. It also accepts
// "parameters" for "arguments" and arguments encoded as a JSON string, the
// two shapes small models most often write.
func parseTextToolCall(body string) (string, json.RawMessage, bool) {
	var wire struct {
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
		Parameters json.RawMessage `json:"parameters"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &wire) != nil {
		return "", nil, false
	}
	name := strings.TrimSpace(wire.Name)
	if name == "" || len(name) > 1024 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", nil, false
	}
	args := wire.Arguments
	if len(args) == 0 {
		args = wire.Parameters
	}
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	var encoded string
	if json.Unmarshal(args, &encoded) == nil {
		args = json.RawMessage(encoded)
	}
	if !jsonObject(args) {
		return "", nil, false
	}
	return name, append(json.RawMessage(nil), args...), true
}
