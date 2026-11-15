package tools

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// runUntilStopped gives control back the moment a call's context ends.
// Operator Stop (or the call's deadline) must win at every point, even inside
// a handler that never checks its context: 2026-10-27 an fs list kept
// stat-ing 2.5 million paths for 11 seconds after five Stops and then
// reported success. The handler keeps running on its already-cancelled
// context, finishes in the background, and its late result is logged and
// discarded. A result that is already in hand when the stop lands still wins.
func runUntilStopped(ctx context.Context, call ToolCall, run func() (ToolResult, error)) (ToolResult, error) {
	type outcome struct {
		result ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	started := time.Now()
	go func() {
		result, err := run()
		done <- outcome{result, err}
	}()
	select {
	case finished := <-done:
		return finished.result, finished.err
	case <-ctx.Done():
	}
	select {
	case finished := <-done:
		return finished.result, finished.err
	default:
	}
	cause := context.Cause(ctx)
	slog.Default().Info("tool call released on stop", "module", "tools", "receipt", true,
		"tool", call.Name, "tool_call_id", call.ID, "cause", fmt.Sprint(cause),
		"elapsed_ms", time.Since(started).Milliseconds())
	go func() {
		late := <-done
		slog.Default().Info("released tool call finished after stop", "module", "tools", "receipt", true,
			"tool", call.Name, "tool_call_id", call.ID, "result_discarded", true,
			"is_error", late.err != nil || late.result.IsError, "elapsed_ms", time.Since(started).Milliseconds())
	}()
	if projected, ok := projectedStopResult(ctx, ctx.Err()); ok {
		return bindToolResultIdentity(projected, call.ID), nil
	}
	return errorToolResultFromError(call.ID, ctx.Err()), nil
}
