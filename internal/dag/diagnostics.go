package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// diagnosticCause is the closed reason code for err: what a run document, a
// receipt or a person may be shown. It never carries request bodies or
// downstream error text, which is why its last case is a bare
// "internal_failure". It is a reason code, not a diagnostic: a unit event
// carries diagnosticUnitCause instead, which keeps the whole cause.
func diagnosticCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code)
	}
	if errors.Is(err, context.Canceled) {
		return "context_cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	return "internal_failure"
}

// diagnosticUnitCause is the typed cause a unit event carries for err, in the
// phase the failing work was in. Nothing is flattened: a typed error keeps its
// code, retryability and underlying cause; any other error keeps its Go type,
// its text and its unwrap chain. The text is raw here on purpose; diag bounds
// and redacts Detail and Chain when it writes the event, so this goes only on
// a diag.Unit (SetCause), never on a plain log line.
//
// A typed error's own phase wins over phase. A wrapper around a typed error
// (a run-write disposition, a join) keeps its own text as the first chain
// link, so the wrapper is not lost behind the typed error it carries.
func diagnosticUnitCause(phase seam.Phase, err error) seam.Cause {
	if err == nil {
		return seam.Cause{}
	}
	var typed seam.TypedError
	var c seam.Cause
	if errors.As(err, &typed) {
		c = seam.CauseFromTypedError(typed)
		if _, direct := err.(seam.TypedError); !direct {
			c.Chain = append([]string{err.Error()}, c.Chain...)
		}
	} else {
		c = seam.Cause{Source: "go", Type: fmt.Sprintf("%T", err), Detail: err.Error()}
		for next := errors.Unwrap(err); next != nil && len(c.Chain) < 8; next = errors.Unwrap(next) {
			c.Chain = append(c.Chain, next.Error())
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.Source, c.Type = "context", "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		c.Source, c.Type, c.Code = "context", "canceled", seam.CodeCancelled
	}
	if c.Phase == "" {
		c.Phase = phase
	}
	return c
}

// unitEnd classifies how a DAG unit that returned a non-nil err ended, and
// what that says about its effect. The classes follow the DAG's own
// vocabulary:
//
//   - a run write that was attempted and could not be read back is unknown,
//     effect unknown: nobody can say whether the change was saved;
//   - cancellation and deadlines are left to diag (cancelled, timeout);
//   - contention (another owner holds the admission or the run file) is
//     superseded with no effect: the pass yielded and the next reconcile
//     repeats it, so it is routine, not an operator problem;
//   - ERR-DAG-HELD is held; ERR-DAG-INVALID and ERR-DAG-CONFLICT are refused;
//   - anything else is left to diag (failed), effect none.
func unitEnd(err error) (seam.UnitOutcome, seam.EffectState) {
	if writeUnconfirmed(err) {
		return seam.UnitOutcomeUnknown, seam.EffectUnknown
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return seam.UnitOutcomeUnset, seam.EffectNone
	}
	if admissionNeedsReconciliation(err) {
		return seam.UnitOutcomeSuperseded, seam.EffectNone
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		switch typed.Code {
		case seam.CodeDAGHeld:
			return seam.UnitOutcomeHeld, seam.EffectNone
		case seam.CodeDAGInvalid, seam.CodeDAGConflict:
			return seam.UnitOutcomeRefused, seam.EffectNone
		}
	}
	return seam.UnitOutcomeUnset, seam.EffectNone
}

// writeUnconfirmed reports a run write this process attempted but could not
// confirm: it may have landed.
func writeUnconfirmed(err error) bool {
	var write *runWriteDispositionError
	return errors.As(err, &write) && write.AttemptedHere
}

// unsavedCount names the count for changes a failed write held: _unconfirmed
// when the write may have landed, _unsaved when it is known not to have.
func unsavedCount(what string, err error) string {
	if writeUnconfirmed(err) {
		return what + "_unconfirmed"
	}
	return what + "_unsaved"
}
