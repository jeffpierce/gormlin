package diag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// outcomeFromError classifies an error that came back with no stated outcome.
func outcomeFromError(err error) seam.UnitOutcome {
	typed, isTyped := typedErrorIn(err)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return seam.UnitOutcomeTimeout
	case errors.Is(err, context.Canceled):
		return seam.UnitOutcomeCancelled
	case isTyped && typed.Code == seam.CodeCancelled:
		return seam.UnitOutcomeCancelled
	}
	return seam.UnitOutcomeFailed
}

// typedErrorIn finds the wire contract's TypedError in err's chain in either
// form producers return it: the value, or a non-nil pointer (as
// message/journal_admission.go typedErrorFromJournal also accepts).
func typedErrorIn(err error) (seam.TypedError, bool) {
	var value seam.TypedError
	if errors.As(err, &value) {
		return value, true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return seam.TypedError{}, false
}

// causeFromError derives a cause from the returned error: the wire contract's
// TypedError when one is anywhere in the error tree (errors.As follows joins),
// otherwise the Go error's type and text. The chain is errorChain's.
func causeFromError(err error) seam.Cause {
	if typed, ok := typedErrorIn(err); ok {
		return seam.CauseFromTypedError(typed)
	}
	c := seam.Cause{Source: "go", Type: fmt.Sprintf("%T", err), Detail: err.Error()}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.Source, c.Type = "context", "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		c.Source, c.Type, c.Code = "context", "canceled", seam.CodeCancelled
	}
	c.Chain = errorChain(err)
	return c
}

// errorChain lists the messages of everything err wraps, depth first: a
// wrapped error's message comes before its own wrapped ones, and each branch
// of a join (errors.Join, several %w) is followed in order. errors.Unwrap
// stops at a join, which would drop every branch. The walk stops at
// maxChainLinks; a nil branch is skipped.
func errorChain(err error) []string {
	var chain []string
	var walk func(error)
	walk = func(e error) {
		for _, next := range wrappedBy(e) {
			if len(chain) >= maxChainLinks {
				return
			}
			if next == nil {
				continue
			}
			chain = append(chain, next.Error())
			walk(next)
		}
	}
	walk(err)
	return chain
}

func wrappedBy(e error) []error {
	switch w := e.(type) {
	case interface{ Unwrap() []error }:
		return w.Unwrap()
	case interface{ Unwrap() error }:
		return []error{w.Unwrap()}
	}
	return nil
}

func causeFromPanic(p any) seam.Cause {
	return seam.Cause{Source: "go", Type: "panic", Detail: fmt.Sprint(p)}
}

// boundCause redacts and bounds every free-text part of c. Code, Phase and
// Retryability are closed vocabularies and are only bounded. Detail and Chain
// carry error text from anywhere in the process, not only tool calls, so they
// get the stricter operator-summary scrub (cookie headers, credential flags,
// URL user-info, data URLs); Source and Type are short names and keep the
// credential-focused one.
func boundCause(c seam.Cause) seam.Cause {
	c.Code = seam.Code(boundText(string(c.Code), maxKeyBytes))
	c.Phase = seam.Phase(boundText(string(c.Phase), maxKeyBytes))
	c.Retryability = seam.Retryability(boundText(string(c.Retryability), maxKeyBytes))
	c.Source = safeText(c.Source, maxKeyBytes)
	c.Type = safeText(c.Type, maxKeyBytes*2)
	c.Detail = safeSummaryText(c.Detail, maxDetailBytes)
	if len(c.Chain) > maxChainLinks {
		c.Chain = c.Chain[:maxChainLinks]
	}
	chain := make([]string, len(c.Chain))
	for i, link := range c.Chain {
		chain[i] = safeSummaryText(link, maxChainBytes)
	}
	c.Chain = chain
	return c
}

// scalarAttr reduces one field to a scalar the sinks cannot fail on. A field
// whose key names a credential keeps its key and loses its value, whatever
// the value's kind. Strings are redacted and bounded; anything that is not a plain scalar is rendered
// with %v first. ok is false when the value could not be rendered at all; the
// field is then kept with a fixed marker so its absence is visible.
func scalarAttr(a slog.Attr) (out slog.Attr, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = slog.String(a.Key, "<unrenderable>"), false
		}
	}()
	v := a.Value.Resolve() // slog recovers a panicking LogValue into an error value
	if sensitiveFieldName(a.Key) {
		return slog.String(a.Key, redactedValue), true
	}
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, safeText(v.String(), maxValueBytes)), true
	case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool, slog.KindDuration:
		return slog.Attr{Key: a.Key, Value: v}, true
	case slog.KindTime:
		return slog.Time(a.Key, v.Time()), true
	}
	raw := v.Any()
	if err, isErr := raw.(error); isErr {
		return slog.String(a.Key, safeText(err.Error(), maxValueBytes)), true
	}
	// %+v keeps struct field names, so a Password field is still named when
	// the redactor reads the rendered text.
	return slog.String(a.Key, safeText(fmt.Sprintf("%+v", raw), maxValueBytes)), true
}

func msOf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
