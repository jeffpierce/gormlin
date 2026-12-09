package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Failure is the host-side record of why a call did not simply succeed. It
// rides on ToolResult.Failure, which is never serialized: the model and the
// wire see the result's text, the unit event sees the typed cause. A cause is
// kept where the failure happens, so nothing downstream has to guess it from
// text.
//
// A producer may set it on a result the model does not see as an error, when
// it knows the call went wrong in a way the result body only describes: a
// navigation whose native dispatch was interrupted after it started, a page
// tool whose effect is uncertain. The unit event then follows the Failure.
type Failure struct {
	Kind  FailureKind
	Cause seam.Cause
	// Effect, when set, is what the producer knows of the outside effect and
	// replaces the one Kind implies: none for a call stopped before its
	// handler ran, unknown for one interrupted after its effect started.
	Effect seam.EffectState
	// OperatorActionable marks a refusal only the operator can clear (the
	// host never froze a tier; an approval is needed and nobody can be asked).
	// RecordCall then marks the unit, so the event is written at WARN whatever
	// the floor. Ordinary refusals the model reads and works around follow the
	// floor at INFO.
	OperatorActionable bool
	// Withheld is a final check that withheld the result's content from the
	// model after the dispatch ran (WithholdOnFailedCheck). Kind, Effect and
	// Cause still say what the dispatch reached.
	Withheld      *seam.Cause
	ReadPathClass string
	ReadRule      string
	ReadCause     string
}

// FailureKind says who answers for a failed call, which decides how loud its
// unit event is (RecordCall).
type FailureKind string

const (
	// FailureTool: the tool answered the model with an error. Routine.
	FailureTool FailureKind = "tool"
	// FailureRefused: admission refused the call (role, tier, permission, an
	// unregistered name). No effect was attempted.
	FailureRefused FailureKind = "refused"
	// FailureCancelled: the invocation's context was cancelled.
	FailureCancelled FailureKind = "cancelled"
	// FailureTimeout: the invocation's deadline passed.
	FailureTimeout FailureKind = "timeout"
	// FailureHost: a host fault (a handler panic, a missing handler, missing
	// wiring). Operator-actionable.
	FailureHost FailureKind = "host"
)

const registrySource = "internal/tools.Registry"

// NotStartedError says a call was stopped before its handler ran: admission
// (an operator wait, a cancelled operation) ended it, so nothing was
// attempted. Cause is the context's cause when it has one.
type NotStartedError struct {
	Message string
	Cause   error
}

func (e *NotStartedError) Error() string { return e.Message }
func (e *NotStartedError) Unwrap() error { return e.Cause }

// EffectUncertain is an error that knows whether its call's outside effect is
// uncertain: sent but never confirmed, or possibly applied before it failed.
// failureFromError records an unknown effect for true; false leaves the effect
// the failure's Kind implies.
type EffectUncertain interface{ EffectUncertain() bool }

type uncertainEffectError struct{ err error }

func (e *uncertainEffectError) Error() string         { return e.err.Error() }
func (e *uncertainEffectError) Unwrap() error         { return e.err }
func (e *uncertainEffectError) EffectUncertain() bool { return true }

// WithUncertainEffect marks err as leaving the call's outside effect unknown,
// unless err already says either way (EffectUncertain). A nil err stays nil.
func WithUncertainEffect(err error) error {
	var known EffectUncertain
	if err == nil || errors.As(err, &known) {
		return err
	}
	return &uncertainEffectError{err: err}
}

var errCompletionFencePanicked = errors.New("tool completion fence panicked")

// completionFailure is a failed or panicked completion fence: a host fault,
// and whatever the handler did is unknown because its result was withheld.
// A prior host fault (a handler panic) is the first fault and is kept.
//
// Only an operator wait's fence can fail, and a Stop (or deadline) during the
// wait is not a host fault: the call was cancelled. The handler's own
// cancellation is kept when it saw the Stop; otherwise the handler finished,
// its result is withheld, and its effect is unknown.
func completionFailure(err error, prior *Failure) *Failure {
	if prior != nil && prior.Kind == FailureHost {
		return prior
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if prior != nil && (prior.Kind == FailureCancelled || prior.Kind == FailureTimeout) {
			return prior
		}
		f := failureFromError(err)
		f.Effect = seam.EffectUnknown
		if f.Cause.Source == "context" {
			f.Cause.Source, f.Cause.Type = registrySource, "stopped_during_operator_wait"
		}
		return f
	}
	f := failureFromError(err)
	f.Kind, f.Effect = FailureHost, seam.EffectUnknown
	if f.Cause.Source == registrySource || f.Cause.Source == "context" {
		f.Cause.Source, f.Cause.Type = registrySource, "completion_fence_failed"
		if errors.Is(err, errCompletionFencePanicked) {
			f.Cause.Type = "completion_fence_panicked"
		}
	}
	return f
}

// failureFromError keeps err's type where it is still known: the wire
// contract's TypedError when one is in the chain, otherwise the Go error's
// type, text and unwrap chain.
func failureFromError(err error) *Failure {
	var evidence interface{ ToolFailureEvidence() *Failure }
	if errors.As(err, &evidence) {
		if failure := evidence.ToolFailureEvidence(); failure != nil {
			return failure
		}
	}
	f := &Failure{Kind: FailureTool}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		f.Cause = seam.CauseFromTypedError(typed)
		if typed.Code == seam.CodeCancelled {
			f.Kind = FailureCancelled
		}
	} else {
		// The uncertainty marker is not the cause: name the error it marks.
		base := err
		if marked, ok := err.(*uncertainEffectError); ok {
			base = marked.err
		}
		f.Cause = seam.Cause{Source: registrySource, Type: fmt.Sprintf("%T", base), Detail: base.Error(), Chain: unwrapChain(base)}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		f.Kind = FailureTimeout
		if f.Cause.Source == registrySource {
			f.Cause.Source, f.Cause.Type = "context", "deadline_exceeded"
		}
	case errors.Is(err, context.Canceled):
		f.Kind = FailureCancelled
		if f.Cause.Source == registrySource {
			f.Cause.Source, f.Cause.Type, f.Cause.Code = "context", "canceled", seam.CodeCancelled
		}
	}
	var notStarted *NotStartedError
	if errors.As(err, &notStarted) {
		// The handler never ran, whatever stopped it.
		f.Effect = seam.EffectNone
		if f.Kind == FailureTool {
			f.Kind = FailureCancelled
		}
		if f.Cause.Source == registrySource || f.Cause.Source == "context" {
			f.Cause.Source, f.Cause.Type = registrySource, "cancelled_before_handler"
			if f.Kind == FailureTimeout {
				// A deadline, not a Stop: no cancellation code or wording.
				f.Cause.Type = "deadline_before_handler"
				if f.Cause.Code == seam.CodeCancelled {
					f.Cause.Code = ""
				}
			}
		}
		if f.Cause.Code == "" && f.Kind != FailureTimeout {
			f.Cause.Code = seam.CodeCancelled
		}
		return f
	}
	var uncertain EffectUncertain
	if errors.As(err, &uncertain) && uncertain.EffectUncertain() {
		f.Effect = seam.EffectUnknown
	}
	return f
}

// unwrapChain is the messages of err's unwrap chain below err, innermost last.
// A joined error contributes its first branch's chain.
func unwrapChain(err error) []string {
	var chain []string
	for next := unwrapOne(err); next != nil && len(chain) < 8; next = unwrapOne(next) {
		chain = append(chain, next.Error())
	}
	return chain
}

func unwrapOne(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		if branches := joined.Unwrap(); len(branches) > 0 {
			return branches[0]
		}
		return nil
	}
	return errors.Unwrap(err)
}

// refusedResult is an admission refusal: the model reads message, the unit
// event reads code and typ.
func refusedResult(callID string, code seam.Code, typ, message string) ToolResult {
	result := errorToolResult(callID, message)
	result.Failure = &Failure{Kind: FailureRefused, Cause: seam.Cause{
		Code: code, Source: registrySource, Type: typ, Detail: message}}
	return result
}

// actionableRefusal is a refusal the operator has to act on (Failure.OperatorActionable).
func actionableRefusal(callID string, code seam.Code, typ, message string) ToolResult {
	result := refusedResult(callID, code, typ, message)
	result.Failure.OperatorActionable = true
	return result
}

// hostFaultResult is a fault in the host's own wiring, not the tool's answer.
func hostFaultResult(callID, typ, message string) ToolResult {
	result := errorToolResult(callID, message)
	result.Failure = &Failure{Kind: FailureHost, Cause: seam.Cause{Source: registrySource, Type: typ, Detail: message}}
	return result
}
