package diag

import (
	"context"
	"errors"
	"fmt"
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
// otherwise the Go error's type and text. The chain is errorChain's. With a
// TypedError, the typed cause's own chain comes first and every other failure
// joined beside it follows, so a sibling is never lost to the typed one.
func causeFromError(err error) seam.Cause {
	if typed, ok := typedErrorIn(err); ok {
		c := seam.CauseFromTypedError(typed)
		c.Chain = append(c.Chain, siblingChain(err)...)
		return c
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

// siblingChain is errorChain without the typed error the cause came from:
// the messages of the failures that came back beside it, depth first. Another
// typed error in the tree is a failure of its own and is kept by its Error
// text (code and the operator-safe Message, never its underlying cause). A
// join's own message is skipped, since it only repeats its branches, and so
// is a wrapper whose one child is the cause's typed error.
func siblingChain(err error) []string {
	chosen := chosenTyped(err)
	var chain []string
	n := 0
	if isTypedError(err) {
		n++
	}
	var walk func(error)
	walk = func(e error) {
		for _, next := range wrappedBy(e) {
			if len(chain) >= maxChainLinks {
				return
			}
			if next == nil {
				continue
			}
			if isTypedError(next) {
				if n != chosen && !isNilTyped(next) {
					chain = append(chain, next.Error())
				}
				n++
				continue
			}
			if _, join := next.(interface{ Unwrap() []error }); !join && !wrapsChosen(next, n == chosen) {
				chain = append(chain, next.Error())
			}
			walk(next)
		}
	}
	walk(err)
	return chain
}

// chosenTyped is the position, among the typed errors of err's tree in the
// order errors.As visits them (a node, then what it wraps, depth first), of
// the one typedErrorIn returns: the first value, else the first non-nil
// pointer. It is -1 when there is none. The walk is bounded by maxTypedWalk
// nodes.
func chosenTyped(err error) int {
	value, pointer, n, seen := -1, -1, 0, 0
	var walk func(error)
	walk = func(e error) {
		if e == nil || seen >= maxTypedWalk {
			return
		}
		seen++
		if isTypedError(e) {
			switch {
			case !isNilTyped(e) && value < 0 && !isPointerTyped(e):
				value = n
			case !isNilTyped(e) && pointer < 0 && isPointerTyped(e):
				pointer = n
			}
			n++
			return
		}
		for _, next := range wrappedBy(e) {
			walk(next)
		}
	}
	walk(err)
	if value >= 0 {
		return value
	}
	return pointer
}

const maxTypedWalk = 256

func isPointerTyped(e error) bool {
	_, isPointer := e.(*seam.TypedError)
	return isPointer
}

func isNilTyped(e error) bool {
	p, isPointer := e.(*seam.TypedError)
	return isPointer && p == nil
}

// wrapsChosen reports a plain wrapper whose one child is the cause's typed
// error (childIsChosen): its message is that error's text again.
func wrapsChosen(e error, childIsChosen bool) bool {
	inner := wrappedBy(e)
	return childIsChosen && len(inner) == 1 && inner[0] != nil && isTypedError(inner[0])
}

func isTypedError(e error) bool {
	switch e.(type) {
	case seam.TypedError, *seam.TypedError:
		return true
	}
	return false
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

func msOf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
