package message

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (a *Authority) parkedWaitCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.parkedWaits
}

func elapsedSince(started time.Time) time.Duration {
	if started.IsZero() {
		return 0
	}
	return time.Since(started)
}

type waitSubjectKey struct{}

// Carry the known DAG hold action, not model-supplied question or ruler text.
func withWaitSubject(ctx context.Context, call tools.ToolCall) context.Context {
	if call.Name == "dag" && tools.WaitSubject(call) == "dag.task_hold" {
		return context.WithValue(ctx, waitSubjectKey{}, true)
	}
	return ctx
}

func waitingOn(ctx context.Context) string {
	if hold, _ := ctx.Value(waitSubjectKey{}).(bool); hold {
		return "operator_or_run_orchestrator"
	}
	return "operator"
}

func (a *Authority) operatorWaitEvent(op *opState, event, callID, queuedBehind string, waited time.Duration, parked int, waiting ...string) {
	if op == nil {
		return
	}
	a.mu.Lock()
	active := 0
	queued := len(op.operatorWaitQueue)
	for _, candidate := range a.inFlight {
		if candidate.dispatchStarted && candidate.executionActive {
			active++
		}
	}
	a.mu.Unlock()
	logger := a.log
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		seam.LogKeyModule, string(seam.ModuleMessage),
		seam.LogKeyOperationID, string(op.operationID),
		seam.LogKeyTraceID, string(op.traceID),
	}
	if len(waiting) != 0 {
		attrs = append(attrs, "waiting_on", waiting[0])
	}
	if queuedBehind != "" {
		attrs = append(attrs, "queued_behind", queuedBehind)
	}
	logger.With(attrs...).Info("message: operator wait state",
		"receipt", true,
		"decision_point", event,
		"tool_call_id", callID,
		"active_count", active,
		"parked_count", parked,
		"queued_count", queued,
		"wait_duration_ms", waited.Milliseconds(),
	)
}
