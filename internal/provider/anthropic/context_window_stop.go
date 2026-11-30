package anthropic

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/diag"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextWindowStopReason is Anthropic's in-band overflow signal. On Claude
// 4.5 and newer the API accepts a request whose input plus max_tokens is over
// the window; if generation then reaches the window it stops with this
// reason. The reply is cut off, and a tool_use block may be incomplete.
// https://platform.claude.com/docs/en/build-with-claude/context-windows
const contextWindowStopReason = "model_context_window_exceeded"

// markContextWindowStop names a reply Anthropic cut at the context window.
// stopReasonFromWire already maps it to max_tokens, so the host never runs a
// cut-off tool call; the marker tells the message authority to show the
// operator, and the attempt's event records the stop.
func markContextWindowStop(unit *diag.Unit, req seam.DispatchRequest, out seam.DispatchOutcome, wire string) seam.DispatchOutcome {
	if wire != contextWindowStopReason || len(out.Evidence) == 0 {
		return out
	}
	out.Evidence[0].ProviderErrorCode = seam.ReplyStoppedAtContextWindow
	unit.Set("context_window_stop", true)
	unit.Set("output_tokens", usageFact(out.Usage, "output_tokens"))
	unit.Set("input_tokens", usageFact(out.Usage, "input_tokens"))
	unit.SetCause(seam.Cause{Source: "anthropic.messages", Type: seam.ReplyStoppedAtContextWindow, Phase: seam.PhaseStream,
		Detail: "reply stopped at the model's context window (stop_reason " + wire + ")"})
	return out
}

// usageFact reads one reported count for an event field, or nil.
func usageFact(usage *seam.Usage, name string) any {
	if usage == nil {
		return nil
	}
	var facts map[string]json.RawMessage
	if json.Unmarshal(usage.Facts, &facts) != nil {
		return nil
	}
	if value, ok := numericFact(facts[name]); ok {
		return value
	}
	return nil
}
