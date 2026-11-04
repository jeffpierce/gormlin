package anthropic

import (
	"encoding/json"
	"log/slog"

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
// operator, and the WARN line is the receipt.
func markContextWindowStop(log *slog.Logger, req seam.DispatchRequest, out seam.DispatchOutcome, wire string) seam.DispatchOutcome {
	if wire != contextWindowStopReason || len(out.Evidence) == 0 {
		return out
	}
	out.Evidence[0].ProviderErrorCode = seam.ReplyStoppedAtContextWindow
	log.Info("anthropic: reply stopped at context window", "receipt", true, "request_id", out.Evidence[0].ProviderRequestID,
		"model", req.Binding.VendorModelID, "stop_reason", wire, "output_tokens", usageFact(out.Usage, "output_tokens"),
		"input_tokens", usageFact(out.Usage, "input_tokens"), "tool_calls", len(out.ToolCalls))
	return out
}

// usageFact reads one reported count for a log line, or nil.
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
