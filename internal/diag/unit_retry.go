package diag

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failure inside work that will be tried again is not an error. The owner
// of the retry (route recovery, an automatic provider activation, Ollama setup
// waiting for its server) runs each try under WithRetry and calls Done when
// the try is over. A unit that ends failed or timed out while a try is in
// progress is INFO instead of ERROR and follows the log floor, like an
// attempt readhttp supersedes, with will_retry=true; its cause stays on the
// record. An unknown effect keeps the WARN every unknown effect gets. A panic,
// an operator-actionable end and a partial or unknown outcome keep their
// level. Every try in progress keeps the last unit end under it that failed
// or timed out, whatever its level: a later failure replaces an earlier one,
// and a parent that ends failed after its child replaces the child, so the
// try names what it finally failed on, such as a reply that did not decode
// after a retried 503. An attempt readhttp supersedes is not kept: the read
// went on. The owner names the kept end (Failure) on its own lines: the one
// WARN it writes when it gives up, and the INFO it writes at every level when
// the work recovers (LogDurable). A read nobody
// tries again runs under no try and logs its failure as before. Work started
// during a try can outlive it: after Done nothing under it is lowered.

// KeyWillRetry marks a unit end a try in progress lowered.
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

// Failed reports whether a unit failed or timed out under s.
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

// keep records a unit end in every try of the chain still in progress, in
// place of the one it kept before: the try names its last failure.
func (s *RetryScope) keep(ev UnitEvent) {
	for ; s != nil; s = s.parent {
		s.mu.Lock()
		if !s.done {
			s.last = retriedFailure{set: true, kind: ev.Kind, cause: ev.Cause}
			s.last.cause.Chain = append([]string(nil), ev.Cause.Chain...)
		}
		s.mu.Unlock()
	}
}

// retryLevel lowers a failed or timed-out unit end under a try in progress
// (unit_finish.go build). It reports whether it did.
func retryLevel(scope *RetryScope, ev *UnitEvent, actionable bool) bool {
	if ev.Outcome != seam.UnitOutcomeFailed && ev.Outcome != seam.UnitOutcomeTimeout {
		return false
	}
	if ev.Panicked || actionable || !scope.active() {
		return false
	}
	ev.MustRecord, ev.Level = false, slog.LevelInfo
	if ev.Effect == seam.EffectUnknown {
		ev.MustRecord, ev.Level = true, slog.LevelWarn
	}
	return true
}

// Failure names one failed try for its owner's line, as one group under key:
// the try's own error (error: redacted, at most 512 bytes) and the last unit
// end that failed under it (unit_kind and cause), each when there is one.
// With neither it is the empty attribute, which no handler writes.
func Failure(key string, try *RetryScope, err error) slog.Attr {
	parts := make([]any, 0, 3)
	if err != nil {
		text, _ := RedactText(err.Error())
		parts = append(parts, slog.String("error", boundText(strings.TrimSpace(text), maxValueBytes)))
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

type durableRecordKey struct{}

// LogDurable writes one INFO record whatever the log floor, with
// durable=true: the plain-record counterpart of Unit.MarkDurable. A retrying
// owner writes it when the work recovers after failed tries, naming what
// failed (Failure), so the cause of a failure that was retried and then
// cleared reaches the retained log at the WARN default too. Like a durable
// unit end it is never a Recent problems row.
func LogDurable(log *slog.Logger, msg string, args ...any) {
	if log == nil {
		log = slog.Default()
	}
	ctx := context.WithValue(context.Background(), durableRecordKey{}, true)
	log.Log(ctx, slog.LevelInfo, msg, append(args, "durable", true)...)
}

// durableRecord reports whether ctx came from LogDurable (handler.go).
func durableRecord(ctx context.Context) bool {
	return ctx != nil && ctx.Value(durableRecordKey{}) != nil
}
