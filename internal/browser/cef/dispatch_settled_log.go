//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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
// The caller decides whether a failure is retried, never the error alone
// (retriedDispatch): a failed post its caller posts again (a retained state
// push, a startup repost; and latest state, posted or replayed, that the
// renderer refused as not active yet and the shell holds for its activation,
// RetryNotReady) is an Info with will_retry and its cause (shell_not_ready
// when the renderer is not active yet), written at every level, and the
// caller writes the one WARN if it keeps failing. Any other failed post, such
// as a menu command nothing posts again or latest state the shell refused for
// another reason, keeps the Warn, not-ready refusals included.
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
		cause, notReady := "dispatch_failed", errors.Is(err, ErrShellNotReady)
		if notReady {
			cause = "shell_not_ready"
		}
		if retry := dispatchRetried(r.ctx); retry == retryAll || retry == retryNotReady && notReady {
			diag.LogRetried(h.log, "cef.dispatch.settled", append(attrs, "cause", cause, "decision", "returned_to_caller")...)
			return
		}
		h.log.Warn("Browser action failed; retry it. If it keeps failing, restart the browser.",
			append(attrs, "cause", cause, "action", "retry; restart the browser if it keeps failing")...)
	case elapsed >= slowDispatchSettle:
		h.log.Info("cef.dispatch.settled", append(attrs, "cause", "slow_elapsed_ms")...)
	default:
		h.log.Debug("cef.dispatch.settled", attrs...)
	}
}
