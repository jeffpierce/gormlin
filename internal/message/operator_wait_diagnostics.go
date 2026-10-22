package message

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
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

func (a *Authority) operatorWaitDuration(op *opState) time.Duration {
	a.mu.Lock()
	started := op.operatorWaitStarted
	a.mu.Unlock()
	return elapsedSince(started)
}

func (a *Authority) operatorWaitEvent(op *opState, event, callID, queuedBehind string, waited time.Duration, parked int) {
	if op == nil {
		return
	}
	a.mu.Lock()
	active := 0
	queued := len(op.operatorWaitQueue)
	for _, candidate := range a.inFlight {
		if candidate.dispatchStarted && !candidate.terminal && candidate.executionActive {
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
