//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// inputFlushTimeout bounds the diag barrier that runs on the CEF UI thread
// before a native input unit. The file consumer normally answers in well
// under a millisecond; the bound only matters when the disk or queue stalls.
const inputFlushTimeout = 200 * time.Millisecond

type inputDispatchTrace struct {
	dispatch diag.Dispatch
	handle   Handle
	unit     string
	flush    string
	flushMS  int64
	started  time.Time
}

// beginInputDispatch runs on the CEF UI thread after the input guard and
// immediately before one native unit. It reads the native preflight, writes
// diag.InputDispatchingMessage, and waits (bounded) until the file sink has
// written it, so the receipt survives if the native call kills the process.
// Without a caller-named dispatch it returns nil unless always is set (the
// wheel: every native wheel is receipted). Native args are the exact values
// handed to the shim.
func (h *Host) beginInputDispatch(ctx context.Context, handle Handle, unit string, always bool, native ...slog.Attr) *inputDispatchTrace {
	d, ok := diag.DispatchFrom(ctx)
	if !ok {
		if !always {
			return nil
		}
		d = diag.Dispatch{ID: string(seam.NewOpaqueID()), Action: unit}
	}
	t := &inputDispatchTrace{dispatch: d, handle: handle, unit: unit}
	attrs := make([]any, 0, 10+len(d.Attrs)+len(native))
	attrs = append(attrs, "module", moduleBrowser, "receipt", true, "dispatch_id", d.ID,
		"action", d.Action, "native_unit", unit, "handle", int(handle))
	for _, attr := range d.Attrs {
		attrs = append(attrs, attr)
	}
	for _, attr := range native {
		attrs = append(attrs, attr)
	}
	attrs = append(attrs, "preflight", readInputPreflight(handle))
	h.log.Info(diag.InputDispatchingMessage, attrs...)
	flushStarted := time.Now()
	// The native unit runs even if the caller cancels now, so the barrier
	// must not be skipped by that cancellation; only its own bound ends it.
	err := diag.FlushBefore(context.WithoutCancel(ctx), h.log.Handler(), inputFlushTimeout)
	t.flushMS = time.Since(flushStarted).Milliseconds()
	switch {
	case err == nil:
		t.flush = "written"
	case errors.Is(err, diag.ErrFlushUnsupported):
		t.flush = "unsupported"
	default:
		t.flush = "failed"
		h.log.Warn("browser input flush failed", "module", moduleBrowser, "receipt", true,
			"dispatch_id", d.ID, "action", d.Action, "native_unit", unit, "handle", int(handle),
			"flush_ms", t.flushMS, "cause", err.Error(), "effect", "dispatching_receipt_may_not_survive_a_crash")
	}
	t.started = time.Now()
	return t
}

// endInputDispatch records whether the shim issued the native unit. CEF
// dispatch alone does not confirm that the renderer received the event.
func (h *Host) endInputDispatch(t *inputDispatchTrace, err error) {
	if t == nil {
		return
	}
	outcome, decision, code, detail, cause := "dispatched", "dispatched", "", "", "native_wheel_status_ok"
	if t.unit != "wheel" {
		outcome, decision, cause = "issued", "issued", "native_input_issued"
	}
	var dispatchErr *DispatchError
	var wheelErr *WheelError
	switch {
	case errors.As(err, &wheelErr):
		outcome, decision = "refused", "refused"
		code, detail, cause = wheelErr.Code, wheelErr.Detail, wheelErr.Detail
	case errors.As(err, &dispatchErr):
		outcome = "refused"
		if dispatchErr.EffectStarted {
			outcome = "effect_uncertain"
		}
		decision, code = outcome, dispatchErr.Code
		if dispatchErr.Cause != nil {
			detail = dispatchErr.Cause.Error()
		}
		cause = "acquire_host_returned_null"
	case err != nil:
		outcome, decision, code, cause = "refused", "refused", "unnamed", "unnamed_wheel_refusal"
	}
	attrs := []any{"module", moduleBrowser, "receipt", true}
	for _, attr := range t.dispatch.Attrs {
		attrs = append(attrs, attr)
	}
	attrs = append(attrs, "dispatch_id", t.dispatch.ID, "action", t.dispatch.Action,
		"native_unit", t.unit, "handle", int(t.handle), "native_ms", time.Since(t.started).Milliseconds(),
		"flush", t.flush, "flush_ms", t.flushMS, "outcome", outcome, "decision", decision,
		"cause", cause, "error_code", code, "error_detail", detail)
	h.log.Info(diag.InputDispatchedMessage, attrs...)
}
