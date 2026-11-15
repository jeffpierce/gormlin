package anthropic

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserved thinking (Anthropic model migration notes): on accounts created on or after 2026-08-31 a signed thinking
// block is valid only while the system prompt, tools and every earlier message
// are unchanged. Gormlin legitimately changes its system prompt mid-
// conversation (compaction checkpoints, goals, inbox trust, recovery notes,
// agent edits), so a replay can be rejected with HTTP 400 "The block is bound
// to a different conversation". The vendor's two recoveries are applied here,
// in order: replay with thinking.block_binding.prefix_mismatch_behavior =
// "drop_block" under the thinking-binding-controls beta (the API drops only the
// invalid blocks), and, where that beta is refused, strip every thinking block
// from the history and retry once. Visible text and tool history are never
// touched, and the durable transcript keeps every block.
const thinkingBindingBeta = "thinking-binding-controls-2026-08-01"

// Recovery observations belong to one exact route generation and model. The
// activation authority rotates RouteGeneration for endpoint/settings or credential
// changes (provider_generation_decision.go); neither an account nor model alone
// establishes that evidence. Incomplete coordinates never retain observations.
var bindingModes sync.Map

func recoveryKey(binding seam.BindingCoordinate) seam.BindingCoordinate {
	binding.ModelBindingID = "" // model bindings are not route ownership
	return binding
}

func recoveryScopeComplete(binding seam.BindingCoordinate) bool {
	return completeAssistantBinding(binding) && binding.RouteGeneration > 0
}

func rememberedBindingMode(binding seam.BindingCoordinate) string {
	if recoveryScopeComplete(binding) {
		if value, ok := bindingModes.Load(recoveryKey(binding)); ok {
			return value.(string)
		}
	}
	return ""
}

func rememberBindingMode(binding seam.BindingCoordinate, mode string) {
	if recoveryScopeComplete(binding) {
		bindingModes.Store(recoveryKey(binding), mode)
	}
}

// providerErrorMessage reads the provider's message for local decisions only.
// It is never logged, persisted or shown: it can echo submitted content.
func providerErrorMessage(prefix []byte) (string, string) {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(prefix, &body) != nil {
		return "", ""
	}
	return body.Error.Type, body.Error.Message
}

// thinkingBindingRejection classifies a 400 about a replayed thinking block:
// "conversation" when the block is bound to a different conversation (the
// preserved-thinking check), "signature" for any other invalid signature.
// Both phrases sit in the first ~170 bytes of Anthropic's message, so a body
// too long to parse as JSON is still classified from its raw bytes.
func thinkingBindingRejection(prefix []byte) string {
	kind, message := providerErrorMessage(prefix)
	if kind == "" && message == "" {
		raw := strings.ToLower(string(prefix))
		if !strings.Contains(raw, `"invalid_request_error"`) {
			return ""
		}
		if strings.Contains(raw, "bound to a different conversation") {
			return "conversation"
		}
		if strings.Contains(raw, "invalid `signature` in `thinking` block") {
			return "signature"
		}
		return ""
	}
	if kind != "invalid_request_error" {
		return ""
	}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "bound to a different conversation") || strings.Contains(lower, "prefix_mismatch_behavior") {
		return "conversation"
	}
	if strings.Contains(lower, "signature") && strings.Contains(lower, "thinking") {
		return "signature"
	}
	return ""
}

// betaRejected reports a 400 naming the anthropic-beta header or the
// block_binding field the beta enables: this credential cannot use drop_block.
// The preserved-thinking 400 itself names block_binding (and, without the
// header, anthropic-beta), so it is never read as a refused beta.
func betaRejected(prefix []byte) bool {
	kind, message := providerErrorMessage(prefix)
	lower := strings.ToLower(message)
	return kind == "invalid_request_error" && thinkingBindingRejection(prefix) == "" &&
		(strings.Contains(lower, "anthropic-beta") || strings.Contains(lower, "block_binding"))
}

// withDropBlock asks the API to drop invalidated thinking blocks instead of
// rejecting the request. It applies only to a request that already carries
// adaptive or budget thinking, the shapes the control is accepted beside.
func withDropBlock(body []byte) ([]byte, bool) {
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil || len(request["thinking"]) == 0 {
		return body, false
	}
	var thinking map[string]json.RawMessage
	if json.Unmarshal(request["thinking"], &thinking) != nil {
		return body, false
	}
	var kind string
	if json.Unmarshal(thinking["type"], &kind) != nil || (kind != "adaptive" && kind != "enabled") {
		return body, false
	}
	thinking["block_binding"] = json.RawMessage(`{"prefix_mismatch_behavior":"drop_block"}`)
	raw, err := json.Marshal(thinking)
	if err != nil {
		return body, false
	}
	request["thinking"] = raw
	out, err := json.Marshal(request)
	if err != nil {
		return body, false
	}
	return out, true
}

// withoutThinkingBlocks removes every thinking and redacted_thinking block from
// the replayed history (text, tool_use and tool_result stay) and drops a
// message the removal empties. It returns the count removed.
func withoutThinkingBlocks(body []byte) ([]byte, int, bool) {
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil {
		return body, 0, false
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(request["messages"], &messages) != nil {
		return body, 0, false
	}
	removed := 0
	kept := make([]map[string]json.RawMessage, 0, len(messages))
	for _, message := range messages {
		var blocks []json.RawMessage
		if json.Unmarshal(message["content"], &blocks) != nil {
			kept = append(kept, message)
			continue
		}
		retained := make([]json.RawMessage, 0, len(blocks))
		for _, block := range blocks {
			var head struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(block, &head) == nil && (head.Type == "thinking" || head.Type == "redacted_thinking") {
				removed++
				continue
			}
			retained = append(retained, block)
		}
		if len(retained) == 0 {
			continue
		}
		content, err := json.Marshal(retained)
		if err != nil {
			return body, 0, false
		}
		message["content"] = content
		kept = append(kept, message)
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return body, 0, false
	}
	request["messages"] = encoded
	out, err := json.Marshal(request)
	if err != nil {
		return body, 0, false
	}
	return out, removed, true
}
