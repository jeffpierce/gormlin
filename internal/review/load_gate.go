package review

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The review book is read from disk after startup, off the path that paints
// the chat (Host.Load). Reads wait up to 15 seconds; commands wait 2 seconds
// and keep the existing review_loading refusal. The gate never answers with
// an empty book, which would look like "nothing to review".
const (
	loadWaitBound    = 15 * time.Second // leaves room inside the page's 20-second read deadline
	commandWaitBound = 2 * time.Second
	innerWaitBound   = 30 * time.Second // longest the host's own work (a DAG offer) waits: it cannot be asked again
	loadRetryAfter   = 1500 * time.Millisecond
	loadRetryEvery   = 15 * time.Second // a failed load is tried again by a request at most this often
)

type gateState int

const (
	gatePending gateState = iota // armed, load not started
	gateLoading
	gateLoaded
	gateFailed
)

// loadGate is the zero-value-safe gate of one book. Until a Host arms it,
// nothing is held and the book reads its runs on first use, as a bare Store
// always has.
type loadGate struct {
	held atomic.Bool // true from arm until the load succeeds

	mu     sync.Mutex
	state  gateState
	done   chan struct{} // closed when the current attempt ends
	err    error         // why the last attempt failed
	last   time.Time     // when the last attempt ended or a retry was started
	loader func()        // starts one load attempt in the background
}

// arm holds the gate shut until run succeeds. loader starts a load in the
// background; a request uses it when nobody has started the load, or when the
// last attempt failed long enough ago.
func (g *loadGate) arm(loader func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.loader != nil {
		return
	}
	g.loader, g.state, g.done = loader, gatePending, make(chan struct{})
	g.held.Store(true)
}

// run performs one load attempt. Callers that arrive while one is running
// share its outcome; a loaded gate answers at once.
func (g *loadGate) run(attempt func() error) error {
	g.mu.Lock()
	switch g.state {
	case gateLoaded:
		g.mu.Unlock()
		return nil
	case gateLoading:
		done := g.done
		g.mu.Unlock()
		<-done
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.state == gateLoaded {
			return nil
		}
		return g.err
	case gateFailed:
		g.done = nil
	}
	if g.done == nil {
		g.done = make(chan struct{})
	}
	g.state = gateLoading
	done := g.done
	g.mu.Unlock()
	err := attempt()
	g.mu.Lock()
	g.last = time.Now()
	if err == nil {
		g.state, g.err = gateLoaded, nil
		g.held.Store(false)
	} else {
		g.state, g.err = gateFailed, err
	}
	close(done)
	g.mu.Unlock()
	return err
}

// nudge starts a load when none is running and none is coming: the host was
// built but nobody called Load, or the last attempt failed a while ago.
func (g *loadGate) nudge() {
	g.mu.Lock()
	start := g.loader != nil && (g.state == gatePending || (g.state == gateFailed && time.Since(g.last) >= loadRetryEvery))
	if start && g.state == gateFailed {
		g.last = time.Now()
	}
	loader := g.loader
	g.mu.Unlock()
	if start {
		go loader()
	}
}

// await returns nil once the book is readable. It waits up to bound; expiry
// returns the established review_loading refusal and a warning receipt, while a
// failed load returns its real cause. caller names the route or tool for the log.
func (g *loadGate) await(ctx context.Context, caller string, bound time.Duration, log *slog.Logger) error {
	if !g.held.Load() {
		return nil
	}
	started := time.Now()
	g.nudge()
	g.mu.Lock()
	state, done, cause := g.state, g.done, g.err
	g.mu.Unlock()
	outcome := "ready"
	var err error
	if state == gateFailed {
		outcome, err = "load_failed", loadFailedError(cause)
	} else {
		var timer *time.Timer
		var timeout <-chan time.Time
		if bound > 0 {
			timer = time.NewTimer(bound)
			timeout = timer.C
		}
		select {
		case <-done:
			g.mu.Lock()
			state, cause = g.state, g.err
			g.mu.Unlock()
			if state != gateLoaded {
				outcome, err = "load_failed", loadFailedError(cause)
			}
		case <-timeout:
			outcome, err = "still_loading", loadingError()
		case <-ctx.Done():
			outcome, err = "cancelled", ctx.Err()
		}
		if timer != nil {
			timer.Stop()
		}
	}
	if caller == "" {
		caller = "review.internal"
	}
	attrs := []any{"module", "review", "caller", caller, "waited_ms", time.Since(started).Milliseconds(), "outcome", outcome}
	if err != nil {
		attrs = append(attrs, "cause", err.Error())
	} else {
		attrs = append(attrs, "cause", "review_history_load_in_progress", "receipt", true)
	}
	if outcome == "still_loading" {
		log.Warn("review history load wait expired", append(attrs, "receipt", true)...)
	} else {
		log.Info("review request waited for load", attrs...)
	}
	return err
}

func loadingError() error {
	retry := loadRetryAfter.Milliseconds()
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient, CauseType: seam.RefusalStartupIncomplete,
		Message: "Review history is still loading. Try again in a couple of seconds.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "review_loading", Reason: "review_loading",
			Message: "the retained review runs are being read after startup", RetryAfterMS: &retry}}
}

func loadFailedError(cause error) error {
	retry := loadRetryEvery.Milliseconds()
	text := "unknown"
	if cause != nil {
		text = cause.Error()
	}
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, CauseType: seam.RefusalDependencyUnavailable,
		Message:         "Review history could not be loaded: " + text + ". Gormlin tries again on the next request.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "review_load_failed", Reason: "review_load_failed", Message: text, RetryAfterMS: &retry}}
}

// IsLoading reports whether err is the refusal a request gets while the review
// book is still being read after startup.
func IsLoading(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == "review_loading"
}

type callerKey struct{}

// WithCaller names the route or tool a request comes from, for the log line
// that records how long it waited for the load.
func WithCaller(ctx context.Context, caller string) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

func callerOf(ctx context.Context, fallback string) string {
	if name, ok := ctx.Value(callerKey{}).(string); ok && name != "" {
		return name
	}
	return fallback
}

// ready is the gate check of every public entry point that has a context.
func (s *Store) ready(ctx context.Context, method string) error {
	if s == nil || s.book == nil {
		return nil
	}
	return s.book.gate.await(ctx, callerOf(ctx, method), loadWaitBound, s.log)
}

// readyCommand preserves the short retryable refusal for commands. A command
// may take effect after its page has stopped waiting, so it is never retried.
func (s *Store) readyCommand(ctx context.Context, method string) error {
	if s == nil || s.book == nil {
		return nil
	}
	return s.book.gate.await(ctx, callerOf(ctx, method), commandWaitBound, s.log)
}
