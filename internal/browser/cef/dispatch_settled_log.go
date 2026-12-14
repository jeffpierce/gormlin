//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"time"
)

var ErrStageFeedSuperseded = errors.New("browser stage feed superseded")

// slowDispatchSettle is the settle time at which a successful dispatch is
// worth a line at Info: a browser action that took this long is a page or a
// queue to read about afterwards.
const slowDispatchSettle = time.Second

// logSettled records how one dispatch ended. Every browser action and poll
// settles one, so a completed, fast dispatch is Debug. A dispatch that failed
// is a Warn naming the error (a cancelled or timed-out one is the caller
// leaving, so Info), and a slow one is an Info with cause slow_elapsed_ms.
// A shell page post the renderer refused because it is not active yet
// (ErrShellNotReady) is an Info with cause shell_not_ready: the refusal goes
// back to the post's caller, which holds the message and posts it again (a
// retained state push, a deferred startup state; each logs its own retry and
// its one WARN) or reports the failure on its own line (a reply).
func (h *Host) logSettled(r *doRequest, err error, started bool) {
	elapsed := time.Since(r.queuedAt)
	outcome := "completed"
	if err != nil {
		outcome = "failed"
	}
	attrs := []any{"module", dispatchModule(r.ctx), "dispatch_id", r.id, "outcome", outcome,
		"effect_started", started, "elapsed_ms", elapsed.Milliseconds()}
	switch {
	case err != nil:
		attrs = append(attrs, "error", err.Error())
		if errors.Is(err, ErrStageFeedSuperseded) {
			h.log.Debug("cef.dispatch.settled", append(attrs, "cause", "superseded")...)
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			h.log.Info("cef.dispatch.settled", append(attrs, "cause", "caller_gave_up")...)
			return
		}
		if errors.Is(err, ErrShellNotReady) {
			h.log.Info("cef.dispatch.settled", append(attrs, "cause", "shell_not_ready", "decision", "returned_to_caller")...)
			return
		}
		h.log.Warn("Browser action failed; retry it. If it keeps failing, restart the browser.",
			append(attrs, "cause", "dispatch_failed", "action", "retry; restart the browser if it keeps failing")...)
	case elapsed >= slowDispatchSettle:
		h.log.Info("cef.dispatch.settled", append(attrs, "cause", "slow_elapsed_ms")...)
	default:
		h.log.Debug("cef.dispatch.settled", attrs...)
	}
}
