package diag

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failure inside work that will be tried again is not an error. The owner
// of the retry (route recovery, an automatic provider activation, Ollama setup
// reading its server) runs each try under WithRetry and calls Done when the
// try is over. A unit that ends failed or timed out while a try is in
// progress is INFO instead of ERROR, with will_retry=true and its own cause,
// and it is written at every log level, like every other retried failure
// (LogRetried, RetriedFailure, a read attempt readhttp supersedes), so no
// cause of a retried failure is left out of the retained log. An unknown
// effect keeps the WARN every unknown effect gets. A panic, an
// operator-actionable end and a partial or unknown outcome keep their level.
// Every try in progress keeps the last failure under it: a unit end that
// failed or timed out, or a failure no unit ended with (RetriedFailure, such
// as a reply that answered 200 and said no). A later failure replaces an
// earlier one, and a parent that ends failed after its child replaces the
// child, so the try names what it finally failed on; a parent that ended with
// nothing but a context's own error (bareEnd) keeps the child's. The owner's
// WARNs, at most one start-failing WARN and one give-up WARN per wait, are
// written at every level too (LogRetryWarn). An attempt readhttp supersedes
// is not kept: the read went on. The owner names the kept failure (Failure)
// on its own lines: the WARN it writes when it starts failing or gives up,
// and the receipt it writes at every level when the work recovers
// (LogDurable). A read
// nobody tries again runs under no try and logs its failure as before. Work
// started during a try can outlive it: after Done nothing under it is lowered.

// KeyWillRetry marks a failure its owner tries again.
const KeyWillRetry = "will_retry"

// RetryScope is one try of retried work. A try started inside another one
// reports what fails under it to both.
type RetryScope struct {
	parent *RetryScope
	mu     sync.Mutex
	done   bool
	last   retriedFailure
}

type retriedFailure struct {
	set   bool
	kind  string
	cause seam.Cause
}

type retryKey struct{}

// WithRetry marks ctx as one try of work its owner will try again if it
// fails, and returns the scope that collects what fails under it. Call Done
// when the try ends.
func WithRetry(ctx context.Context) (context.Context, *RetryScope) {
	if ctx == nil {
		ctx = context.Background()
	}
	s := &RetryScope{parent: RetryScopeFrom(ctx)}
	return context.WithValue(ctx, retryKey{}, s), s
}

// RetryScopeFrom is the innermost try ctx carries, or nil.
func RetryScopeFrom(ctx context.Context) *RetryScope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(retryKey{}).(*RetryScope)
	return s
}

// Retrying reports whether ctx is inside a try still in progress.
func Retrying(ctx context.Context) bool { return RetryScopeFrom(ctx).active() }

// Done ends the try. What it kept stays readable. Nil-safe and repeatable.
func (s *RetryScope) Done() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.done = true
	s.mu.Unlock()
}

// Failed reports whether something failed under s: a unit that failed or
// timed out, or a RetriedFailure.
func (s *RetryScope) Failed() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last.set
}

// active reports whether a try in s's chain is still in progress.
func (s *RetryScope) active() bool {
	for ; s != nil; s = s.parent {
		s.mu.Lock()
		done := s.done
		s.mu.Unlock()
		if !done {
			return true
		}
	}
	return false
}

// keeps reports whether a unit with this outcome is kept by a try in s's chain.
func (s *RetryScope) keeps(outcome seam.UnitOutcome) bool {
	switch outcome {
	case seam.UnitOutcomeFailed, seam.UnitOutcomeTimeout:
		return s.active()
	}
	return false
}

// keep records one failure (a unit's kind and its resolved, bounded cause) in
// every try of the chain still in progress, in place of the one it kept
// before: the try names its last failure. A bare end (a unit that ended with
// nothing but a context's own error, bareEnd) never replaces a failure a try
// already kept, such as the HTTP attempt under it that timed out with its
// address: the try goes on naming what timed out.
func (s *RetryScope) keep(kind string, cause seam.Cause, bare bool) {
	for ; s != nil; s = s.parent {
		s.mu.Lock()
		if !s.done && !(bare && s.last.set) {
			s.last = retriedFailure{set: true, kind: kind, cause: cause}
			s.last.cause.Chain = append([]string(nil), cause.Chain...)
		}
		s.mu.Unlock()
	}
}

// bareEnd reports whether a unit ended with only context.DeadlineExceeded or
// context.Canceled itself and no cause of its own (setCause): its cause says
// that time ran out or the caller left, not what failed.
func bareEnd(err error, setCause seam.Cause) bool {
	return setCause.IsZero() && (err == context.DeadlineExceeded || err == context.Canceled)
}

// retryLevel lowers a failed or timed-out unit end under a try in progress
// (unit_finish.go build): INFO, written at every level. It reports whether it
// did.
func retryLevel(scope *RetryScope, ev *UnitEvent, actionable bool) bool {
	if ev.Outcome != seam.UnitOutcomeFailed && ev.Outcome != seam.UnitOutcomeTimeout {
		return false
	}
	if ev.Panicked || actionable || !scope.active() {
		return false
	}
	ev.MustRecord, ev.Level = true, slog.LevelInfo
	if ev.Effect == seam.EffectUnknown {
		ev.Level = slog.LevelWarn
	}
	return true
}

// Failure names one failed try for its owner's line, as one group under key:
// the try's own error (error: ErrorText) and the last failure under it
// (unit_kind and cause), each when there is one. With neither it is the empty
// attribute, which no handler writes.
func Failure(key string, try *RetryScope, err error) slog.Attr {
	parts := make([]any, 0, 3)
	if err != nil {
		parts = append(parts, slog.String("error", ErrorText(err)))
	}
	if try != nil {
		try.mu.Lock()
		last := try.last
		try.mu.Unlock()
		if last.set {
			parts = append(parts, slog.String(seam.KeyUnitKind, last.kind), causeGroup(last.cause))
		}
	}
	if len(parts) == 0 {
		return slog.Attr{}
	}
	return slog.Group(key, parts...)
}
