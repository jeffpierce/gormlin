package anthropic

import (
	"sort"
	"strings"
)

// StopReasonError is a reply Anthropic ended before it was finished: a safety
// classifier refusal (stop_reason "refusal", HTTP 200) or the max_tokens
// ceiling. The stream already emitted message.failed; the adapter words the
// outcome for the user (adapter_failure.go). A reply cut at the context window
// (model_context_window_exceeded) is not one: it completes as max_tokens and
// the reactive context-overflow work marks and announces it.
type StopReasonError struct {
	Reason   string
	Category string
}

func (e *StopReasonError) Error() string {
	if e.Category != "" {
		return "anthropic reply ended early: stop_reason=" + e.Reason + " category=" + e.Category
	}
	return "anthropic reply ended early: stop_reason=" + e.Reason
}

func earlyStopReason(reason string) bool {
	switch reason {
	case "refusal", "max_tokens":
		return true
	}
	return false
}

// boundedToken keeps a provider token (error type, refusal category) only when
// it is a short lower-case identifier; anything else is dropped, never echoed.
func boundedToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return ""
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' && r != '.' {
			return ""
		}
	}
	return value
}

// inputTransformation is one entry of the response's input_transformations
// array (thinking-binding-controls beta): which replayed block the API dropped
// and why. Unknown types and reasons are counted, never interpreted.
type inputTransformation struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// logInputTransformations makes a provider-side drop of replayed reasoning
// visible: the reply proceeds, but without the dropped blocks' reasoning.
func (s *streamState) logInputTransformations(entries []inputTransformation) {
	if len(entries) == 0 {
		return
	}
	reasons := map[string]int{}
	first := ""
	for _, entry := range entries {
		if entry.Type == "thinking_dropped" {
			s.thinkingDropped++
		}
		key := boundedToken(entry.Type) + ":" + boundedToken(entry.Reason)
		reasons[key]++
		if first == "" {
			first = boundedToken(entry.Path)
		}
	}
	keys := make([]string, 0, len(reasons))
	for key := range reasons {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	s.log.WarnContext(s.ctx, "anthropic: provider transformed replayed thinking",
		"decision", "thinking_blocks_dropped_by_provider", "entries", len(entries), "dropped", s.thinkingDropped,
		"types_and_reasons", strings.Join(keys, ","), "first_path", first, "effect", "provider removed thinking blocks from the replayed history")
}
