// ported from gormlin-app internal/mcp/server/hook.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from hook.go for the 300-line bound; this part
// carries the wire payload/response shapes and their parsing methods. See
// hook.go's header for the full split rationale and divergences; this part
// has none of its own beyond the split itself.
package toolface

import (
	"encoding/json"
	"strings"
)

// hookPayload is the UserPromptSubmit hook input, tolerant across harness
// versions (see hook.go's quarry-predecessor note: the prompt text field
// drifted — "prompt", "user_input", "prompt_text" have all been observed
// in the wild — so all three are accepted).
type hookPayload struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	HookEventName  string          `json:"hook_event_name"`
	Prompt         string          `json:"prompt"`
	Model          string          `json:"model"`
	UserInput      string          `json:"user_input"`
	PromptText     string          `json:"prompt_text"`
	Effort         json.RawMessage `json:"effort"`
}

// promptText returns the first populated prompt field.
func (p *hookPayload) promptText() string {
	for _, s := range []string{p.Prompt, p.UserInput, p.PromptText} {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// effortLevel parses the effort field's two observed shapes:
// {"level": "high"} and "high". Empty when absent or unparseable.
func (p *hookPayload) effortLevel() string {
	if len(p.Effort) == 0 {
		return ""
	}
	var obj struct {
		Level string `json:"level"`
	}
	if err := json.Unmarshal(p.Effort, &obj); err == nil && obj.Level != "" {
		return obj.Level
	}
	var s string
	if err := json.Unmarshal(p.Effort, &s); err == nil {
		return s
	}
	return ""
}

// hookResponse is the Claude Code hook output contract. The nesting is
// load-bearing — hookSpecificOutput.hookEventName and
// hookSpecificOutput.additionalContext — because a top-level
// additionalContext is silently ignored.
type hookResponse struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

type hookSpecificOutput struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext,omitempty"`
}
