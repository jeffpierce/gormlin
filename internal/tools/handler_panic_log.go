package tools

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// handlerPanicFailure records a recovered tool-handler panic as a host fault.
// The model only sees "tool handler panicked", so the cause is where the
// evidence lives: the panic's type, its value only when it is an error
// (runtime faults, nil dereferences; an arbitrary panic value could carry tool
// arguments, which stay out of diagnostics), and the panicking frames as the
// chain, innermost first. Call it from the recovering defer, so the frames are
// still the panic's.
//
// A handler released on Stop (stop_wins.go) can panic after Run returned and
// its unit event was written. When the call's context has already ended, the
// panic is also written on its own, with the full stack and the unit's ids, so
// that late fault is not lost with the discarded result.
func handlerPanicFailure(ctx context.Context, call ToolCall, recovered any) *Failure {
	detail := fmt.Sprintf("panic value of type %T", recovered)
	if err, ok := recovered.(error); ok {
		detail = err.Error()
	}
	f := &Failure{Kind: FailureHost, Cause: seam.Cause{Source: registrySource,
		Type: "handler_panic", Detail: detail, Chain: panicFrames(8)}}
	if ctx.Err() != nil {
		unit := diag.UnitFrom(ctx)
		slog.Default().ErrorContext(ctx, "tool handler panicked after its call was released", "module", string(seam.ModuleTools),
			"tool", call.Name, "tool_call_id", call.ID, seam.KeyTraceID, unit.TraceID(), seam.KeyUnitID, unit.UnitID(),
			"panic_type", fmt.Sprintf("%T", recovered), "panic", detail, "stack", string(debug.Stack()))
	}
	return f
}

// panicFrames is up to n frames of the panicking goroutine below the panic
// itself, as "pkg.Func file:line", with runtime frames left out.
func panicFrames(n int) []string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	var out []string
	panicking := false
	for len(out) < n {
		frame, more := frames.Next()
		if frame.Function == "runtime.gopanic" {
			panicking = true
		} else if panicking && !strings.HasPrefix(frame.Function, "runtime.") {
			out = append(out, fmt.Sprintf("%s %s:%d", path.Base(frame.Function), path.Base(frame.File), frame.Line))
		}
		if !more {
			break
		}
	}
	return out
}
