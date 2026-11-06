//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// DispatchError distinguishes refusal before the callback from an interrupted effect
// after it started. Cause preserves errors.Is compatibility with context and
// the pre-existing ErrHostBusy/ErrHostClosed sentinels.
type DispatchError struct {
	Code          string
	EffectStarted bool
	Cause         error
}

func (e *DispatchError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if native, ok := e.Cause.(*NativeInputOwnerError); ok && native.Stage != "" {
		return fmt.Sprintf("cef dispatch: %s (effect_started=%t, native_stage=%s)", e.Code, e.EffectStarted, native.Stage)
	}
	return fmt.Sprintf("cef dispatch: %s (effect_started=%t)", e.Code, e.EffectStarted)
}
func (e *DispatchError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

const (
	dispatchQueued uint32 = iota
	dispatchStarted
	dispatchCancelled
	dispatchCompleted
)

type doRequest struct {
	id             uint64
	ctx            context.Context
	fn             func() error
	duringShutdown bool
	contentCommand bool
	reply          chan error
	state          atomic.Uint32
	queuedAt       time.Time
}

// Do preserves the original synchronous API; context-aware callers use
// DoContext to distinguish queued cancellation from an already-started effect.
func (h *Host) Do(fn func() error) error { return h.DoContext(context.Background(), fn) }

func (h *Host) DoContext(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, false, false)
}

// DoContentContext marks work that mutates or injects input into browser
// content. Linux can refuse this work while a native shell close is pending,
// without blocking the shell channel, state reads, or close acknowledgements.
func (h *Host) DoContentContext(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, false, true)
}

func (h *Host) DoContent(fn func() error) error {
	return h.DoContentContext(context.Background(), fn)
}

// DoHandleMutationContext keeps shell/content handles on the normal dispatch
// path, then checks the live native context on the CEF thread before effects.
func (h *Host) DoHandleMutationContext(ctx context.Context, handle Handle, fn func() error) error {
	if fn == nil {
		return h.DoContext(ctx, nil)
	}
	return h.DoContext(ctx, func() error {
		if err := h.refuseNativeCloseContent(handle); err != nil {
			return err
		}
		return fn()
	})
}

func (h *Host) DoHandleMutation(handle Handle, fn func() error) error {
	return h.DoHandleMutationContext(context.Background(), handle, fn)
}

// doDuringShutdown admits only lifecycle drain work after Linux has closed
// ordinary command admission. Other platforms preserve their existing path.
func (h *Host) doDuringShutdown(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, true, false)
}

func (h *Host) doContext(ctx context.Context, fn func() error, duringShutdown, contentCommand bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return beforeStartError(err)
	}
	if h == nil || fn == nil {
		return &DispatchError{Code: "host_unavailable", Cause: ErrHostClosed}
	}
	r := &doRequest{id: h.dispatchSequence.Add(1), ctx: ctx, fn: fn, duringShutdown: duringShutdown, contentCommand: contentCommand, reply: make(chan error, 1), queuedAt: time.Now()}
	h.dispatchMu.Lock()
	if err := h.dispatchAdmissionErrorLocked(duringShutdown, contentCommand); err != nil {
		h.dispatchMu.Unlock()
		h.log.Info("cef.dispatch.refused", "module", moduleBrowser,
			"dispatch_id", r.id, "outcome", "shutting_down",
			"effect_started", false)
		return &DispatchError{Code: "shutting_down", Cause: err}
	}
	if h.dispatchClosedLocked() {
		h.dispatchMu.Unlock()
		return &DispatchError{Code: "host_unavailable", Cause: ErrHostClosed}
	}
	select {
	case h.cmdCh <- r:
		h.dispatchMu.Unlock()
		h.log.Debug("cef.dispatch.queued", "module", dispatchModule(r.ctx), "dispatch_id", r.id, "depth", len(h.cmdCh), "capacity", cap(h.cmdCh))
	default:
		h.dispatchMu.Unlock()
		h.log.Warn("cef.host.queue_full", "effect", "request_rejected_host_busy", "module", moduleBrowser, "dispatch_id", r.id, "depth", len(h.cmdCh), "cap", cap(h.cmdCh))
		return &DispatchError{Code: "queue_full", Cause: ErrHostBusy}
	}
	select {
	case err := <-r.reply:
		return err
	case <-ctx.Done():
		return h.interruptRequest(r, ctx.Err())
	case <-h.stopCh:
		return h.interruptRequest(r, ErrHostClosed)
	case <-h.doneCh:
		return h.interruptRequest(r, ErrHostClosed)
	}
}

func beforeStartError(cause error) *DispatchError {
	code := "cancelled_before_start"
	if errors.Is(cause, context.DeadlineExceeded) {
		code = "dispatch_timeout"
	}
	if errors.Is(cause, ErrHostClosed) {
		code = "host_unavailable"
	}
	return &DispatchError{Code: code, Cause: cause}
}

func (h *Host) interruptRequest(r *doRequest, cause error) error {
	// A ready native reply is better evidence than a simultaneous cancellation.
	select {
	case err := <-r.reply:
		return err
	default:
	}
	if r.state.CompareAndSwap(dispatchQueued, dispatchCancelled) {
		err := beforeStartError(cause)
		r.reply <- err
		h.log.Info("cef.dispatch.cancelled", "module", moduleBrowser, "dispatch_id", r.id, "outcome", err.Code, "effect_started", false, "queue_wait_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(h.cmdCh))
		return err
	}
	select {
	case err := <-r.reply:
		return err
	default:
	}
	if r.state.Load() == dispatchCancelled {
		// The executor/close path already won cancellation and is publishing
		// its buffered reply; no native work can be running for this request.
		return <-r.reply
	}
	err := &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: cause}
	h.log.Info("cef.dispatch.cancelled", "module", moduleBrowser, "receipt", true, "cause", cause.Error(), "dispatch_id", r.id, "outcome", err.Code, "effect_started", true, "elapsed_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(h.cmdCh))
	return err
}

func (h *Host) executeRequest(r *doRequest) {
	if r == nil {
		return
	}
	h.dispatchMu.Lock()
	if h.dispatchClosedLocked() {
		h.cancelQueued(r, ErrHostClosed)
		h.dispatchMu.Unlock()
		return
	}
	if err := h.dispatchAdmissionErrorLocked(r.duringShutdown, r.contentCommand); err != nil {
		h.cancelQueuedWithError(r, &DispatchError{Code: "shutting_down", Cause: err})
		h.dispatchMu.Unlock()
		return
	}
	if err := r.ctx.Err(); err != nil {
		h.cancelQueued(r, err)
		h.dispatchMu.Unlock()
		return
	}
	if !r.state.CompareAndSwap(dispatchQueued, dispatchStarted) {
		h.dispatchMu.Unlock()
		return
	}
	h.dispatchMu.Unlock()
	// Check at execution as well as admission. If cancellation races this
	// boundary after the claim, the caller may honestly report the interrupted effect.
	if err := r.ctx.Err(); err != nil {
		h.completeRequest(r, beforeStartError(err), false)
		return
	}
	select {
	case <-h.stopCh:
		h.completeRequest(r, beforeStartError(ErrHostClosed), false)
		return
	default:
	}
	h.log.Debug("cef.dispatch.started", "module", dispatchModule(r.ctx), "dispatch_id", r.id, "queue_wait_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(h.cmdCh))
	err := invokeDispatch(r.fn)
	h.completeRequest(r, err, true)
}

func invokeDispatch(fn func() error) (err error) {
	returned := false
	defer func() {
		if !returned {
			recover()
			err = &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: errors.New("cef dispatch callback panicked")}
		}
	}()
	err = fn()
	returned = true
	return err
}

func (h *Host) completeRequest(r *doRequest, err error, started bool) {
	r.reply <- err
	r.state.Store(dispatchCompleted)
	outcome := "completed"
	if err != nil {
		outcome = "failed"
	}
	var dispatchErr *DispatchError
	if errors.As(err, &dispatchErr) {
		outcome = dispatchErr.Code
		started = dispatchErr.EffectStarted
	}
	h.log.Info("cef.dispatch.settled", "module", dispatchModule(r.ctx), "dispatch_id", r.id, "outcome", outcome, "effect_started", started, "elapsed_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(h.cmdCh))
}

func (h *Host) cancelQueued(r *doRequest, cause error) {
	h.cancelQueuedWithError(r, beforeStartError(cause))
}

func (h *Host) cancelQueuedWithError(r *doRequest, err error) {
	if !r.state.CompareAndSwap(dispatchQueued, dispatchCancelled) {
		return
	}
	r.reply <- err
	var dispatchErr *DispatchError
	outcome := "cancelled_before_start"
	if errors.As(err, &dispatchErr) {
		outcome = dispatchErr.Code
	}
	h.log.Info("cef.dispatch.cancelled", "module", moduleBrowser, "dispatch_id", r.id, "outcome", outcome, "effect_started", false, "queue_wait_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(h.cmdCh))
}

func (h *Host) dispatchClosedLocked() bool {
	if h.dispatchClosing {
		return true
	}
	select {
	case <-h.stopCh:
		return true
	case <-h.doneCh:
		return true
	default:
		return false
	}
}

func (h *Host) closeDispatch() {
	h.dispatchMu.Lock()
	defer h.dispatchMu.Unlock()
	if h.dispatchClosing {
		return
	}
	h.dispatchClosing = true
	for {
		select {
		case r := <-h.cmdCh:
			if r != nil {
				h.cancelQueued(r, ErrHostClosed)
			}
		default:
			close(h.doneCh)
			return
		}
	}
}
