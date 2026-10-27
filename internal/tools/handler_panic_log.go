package tools

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// logHandlerPanic records a recovered tool-handler panic. The model only sees
// "tool handler panicked", so this receipt is where the cause lives. It logs
// the tool name, call ID, panic type and stack. The panic value is logged only
// when it is an error (runtime faults, nil dereferences), because an arbitrary
// panic value could carry tool arguments, which stay out of diagnostics.
func logHandlerPanic(call ToolCall, recovered any) {
	attrs := []any{"module", "tools", "receipt", true, "tool", call.Name, "tool_call_id", call.ID,
		"panic_type", fmt.Sprintf("%T", recovered), "stack", string(debug.Stack())}
	if err, ok := recovered.(error); ok {
		attrs = append(attrs, "panic", err.Error())
	}
	slog.Default().Error("tool handler panicked", attrs...)
}
