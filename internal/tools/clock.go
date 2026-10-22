package tools

import (
	"context"
	"time"
)

// ClockToolName is the registered name of the no-argument clock tool.
const ClockToolName = "clock"

// clockInputSchema is the empty-object JSON Schema for a tool that takes no
// arguments.
const clockInputSchema = `{"type":"object","properties":{},"additionalProperties":false}`

// ClockDefinition is the clock tool's advertised definition: no arguments,
// returns the host's current local time as text.
func ClockDefinition() ToolDefinition {
	return ToolDefinition{
		Name:        ClockToolName,
		Description: "Returns the host's current local time as text. Takes no arguments.",
		InputSchema: []byte(clockInputSchema),
	}
}

// ClockHandler returns the host's current local time in RFC1123 with zone,
// e.g. "Mon, 02 Jan 2006 15:04:05 MST". It ignores call.Arguments -- the
// clock tool takes none -- and has no side effects: it neither reads nor
// writes anything beyond the process clock.
func ClockHandler(_ context.Context, _ ToolCall) (string, error) {
	return time.Now().Local().Format(time.RFC1123), nil
}

// RegisterClock registers the clock tool's definition and handler on r.
func RegisterClock(r *Registry) {
	r.Register(ClockDefinition(), ClockHandler)
}
