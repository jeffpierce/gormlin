//go:build windows || darwin || linux

// dispatch_close.go owns the end of the Host's dispatch queue: cancelling a request that never started and
// closing the queue at host shutdown (draining what is still queued as cancelled). Moved out of dispatch.go,
// which keeps the DispatchError type and the request, execute and complete path.

package cef

import (
	"errors"
	"time"
)

func (h *Host) cancelQueued(r *doRequest, cause error) {
	h.cancelQueuedWithError(r, beforeStartError(cause))
}

func (h *Host) cancelQueuedWithError(r *doRequest, err error) {
	if !r.state.CompareAndSwap(dispatchQueued, dispatchCancelled) {
		return
	}
	defer r.finishBody()
	r.stopCancellation()
	if r.ticket != nil {
		r.ticket.settle(err, false)
	}
	if r.reply != nil {
		select {
		case r.reply <- err:
		default:
		}
	}
	var dispatchErr *DispatchError
	outcome := "cancelled_before_start"
	if errors.As(err, &dispatchErr) {
		outcome = dispatchErr.Code
	}
	h.log.Info("cef.dispatch.cancelled", "module", moduleBrowser, "dispatch_id", r.id, "outcome", outcome, "effect_started", false, "queue_wait_ms", time.Since(r.queuedAt).Milliseconds(), "depth", len(r.queue))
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
		case r := <-h.browserStopCh:
			if r != nil {
				h.cancelQueued(r, ErrHostClosed)
			}
		case r := <-h.cmdCh:
			if r != nil {
				h.cancelQueued(r, ErrHostClosed)
			}
		default:
			if !h.life.initializeCalled.Load() {
				processNativeOwner.CompareAndSwap(h, nil)
			}
			close(h.doneCh)
			return
		}
	}
}
