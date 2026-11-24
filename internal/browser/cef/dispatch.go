//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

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
	id                             uint64
	ctx                            context.Context
	fn                             func() error
	guard                          func() error
	duringShutdown, contentCommand bool
	reply                          chan error // compatibility projection; ticket is the retained authority
	state                          atomic.Uint32
	queuedAt                       time.Time
	queue                          chan *doRequest
	ticket                         *DispatchTicket
	cancelWatch                    atomic.Pointer[dispatchCancelStop]
	bodyDone                       func()
}
type dispatchCancelStop struct{ stop func() bool }

func (r *doRequest) finishBody() {
	if r.bodyDone != nil {
		r.bodyDone()
	}
}

func (r *doRequest) stopCancellation() {
	if stop := r.cancelWatch.Swap(nil); stop != nil {
		stop.stop()
	}
}

func (h *Host) Do(fn func() error) error { return h.DoContext(context.Background(), fn) }
func (h *Host) DoContext(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, false, false)
}
func (h *Host) DoContentContext(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, false, true)
}
func (h *Host) DoContent(fn func() error) error { return h.DoContentContext(context.Background(), fn) }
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
func (h *Host) doDuringShutdown(ctx context.Context, fn func() error) error {
	return h.doContext(ctx, fn, true, false)
}

func (h *Host) doContext(ctx context.Context, fn func() error, duringShutdown, contentCommand bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	admission := DispatchOrdinary
	if contentCommand {
		admission = DispatchContent
	}
	if duringShutdown {
		admission = DispatchLifecycle
	}
	ticket := h.enqueueDispatch(ctx, admission, nil, fn)
	_, err := ticket.Wait(ctx)
	if err != nil && ctx.Err() != nil && ticket.request != nil {
		return h.interruptRequest(ticket.request, ctx.Err())
	}
	return err
}

func (h *Host) enqueueDispatch(ctx context.Context, admission DispatchAdmission, guard func() error, fn func() error) *DispatchTicket {
	if ctx == nil {
		ctx = context.Background()
	}
	t := &DispatchTicket{host: h}
	refuse := func(err error) *DispatchTicket { t.settle(err, false); return t }
	if err := ctx.Err(); err != nil {
		return refuse(beforeStartError(err))
	}
	if h == nil || fn == nil {
		return refuse(beforeStartError(ErrHostClosed))
	}
	queue := h.cmdCh
	if admission == dispatchBrowserStop {
		queue = h.browserStopCh
	}
	// Enqueue can race a fast native completion. Its own logging/cancel-watch
	// publication is a separate body from the admitted request's completion.
	enqueueDone := h.life.dispatchBodies.retain()
	defer enqueueDone()
	r := &doRequest{id: h.dispatchSequence.Add(1), ctx: ctx, fn: fn, guard: guard,
		duringShutdown: admission == DispatchLifecycle, contentCommand: admission == DispatchContent,
		reply: make(chan error, 1), queuedAt: time.Now(), queue: queue, ticket: t}
	t.request = r
	t.result.update(func(o *DispatchObservation) { o.ID = r.id })
	h.dispatchMu.Lock()
	if err := h.dispatchAdmissionErrorLocked(r.duringShutdown, r.contentCommand); err != nil {
		h.dispatchMu.Unlock()
		return refuse(&DispatchError{Code: "shutting_down", Cause: err})
	}
	if h.dispatchClosedLocked() {
		h.dispatchMu.Unlock()
		return refuse(beforeStartError(ErrHostClosed))
	}
	r.bodyDone = h.life.dispatchBodies.retain()
	select {
	case queue <- r:
		h.dispatchMu.Unlock()
	default:
		h.dispatchMu.Unlock()
		r.finishBody()
		return refuse(&DispatchError{Code: "queue_full", Cause: ErrHostBusy})
	}
	// Cancellation owns only a queued-to-cancelled transition, never native work.
	// No cancellation goroutine owns a native resource or a cleanup lifetime.
	stop := &dispatchCancelStop{context.AfterFunc(ctx, func() { h.cancelQueued(r, ctx.Err()) })}
	r.cancelWatch.Store(stop)
	if r.state.Load() >= dispatchCancelled {
		r.stopCancellation()
	}
	h.log.Debug("cef.dispatch.queued", "module", dispatchModule(ctx), "dispatch_id", r.id, "depth", len(queue), "capacity", cap(queue), "browser_stop", admission == dispatchBrowserStop)
	return t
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
	h.cancelQueued(r, cause)
	if r.ticket != nil {
		o, _ := r.ticket.Observe()
		if o.Settled {
			return o.Error
		}
	}
	return &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: cause}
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
	if r.ticket != nil {
		r.ticket.result.update(func(o *DispatchObservation) { o.ExecutionClaimed = true })
	}
	if err := r.ctx.Err(); err != nil {
		h.completeRequest(r, beforeStartError(err), false)
		return
	}
	if r.guard != nil {
		if err := invokeDispatch(r.guard); err != nil {
			h.completeRequest(r, err, false)
			return
		}
	}
	if err := r.ctx.Err(); err != nil {
		h.completeRequest(r, beforeStartError(err), false)
		return
	}
	if r.ticket != nil {
		r.ticket.result.update(func(o *DispatchObservation) { o.EffectStarted = true })
	}
	queuedFor := time.Since(r.queuedAt).Milliseconds()
	if r.queue != nil && r.queue == h.browserStopCh {
		err := invokeDispatch(r.fn)
		h.completeRequest(r, err, true)
		h.log.Info("cef.browser_stop.dispatched", "module", moduleBrowser, "receipt", true, "dispatch_id", r.id,
			"queue_wait_ms", queuedFor, "error", err)
	} else {
		h.log.Debug("cef.dispatch.started", "module", dispatchModule(r.ctx), "dispatch_id", r.id, "queue_wait_ms", queuedFor)
		h.completeRequest(r, invokeDispatch(r.fn), true)
	}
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
	defer r.finishBody()
	r.state.Store(dispatchCompleted)
	r.stopCancellation()
	if r.ticket != nil {
		r.ticket.settle(err, started)
	}
	if r.reply != nil {
		select {
		case r.reply <- err:
		default:
		}
	}
	outcome := "completed"
	if err != nil {
		outcome = "failed"
	}
	h.log.Info("cef.dispatch.settled", "module", dispatchModule(r.ctx), "dispatch_id", r.id, "outcome", outcome, "effect_started", started, "elapsed_ms", time.Since(r.queuedAt).Milliseconds())
}
