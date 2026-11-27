package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Failure is the host-side record of why a result is an error. It rides on
// ToolResult.Failure, which is never serialized: the model and the wire see
// the result's text, the unit event sees the typed cause. A cause is kept
// where the failure happens, so nothing downstream has to guess it from text.
type Failure struct {
	Kind  FailureKind
	Cause seam.Cause
	// OperatorActionable marks a refusal only the operator can clear (the
	// host never froze a tier; an approval is needed and nobody can be asked).
	// RecordCall then marks the unit, so the event is written at WARN whatever
	// the floor. Ordinary refusals the model reads and works around follow the
	// floor at INFO.
	OperatorActionable bool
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

// failureFromError keeps err's type where it is still known: the wire
// contract's TypedError when one is in the chain, otherwise the Go error's
// type, text and unwrap chain.
func failureFromError(err error) *Failure {
	f := &Failure{Kind: FailureTool}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		f.Cause = seam.CauseFromTypedError(typed)
		if typed.Code == seam.CodeCancelled {
			f.Kind = FailureCancelled
		}
	} else {
		f.Cause = seam.Cause{Source: registrySource, Type: fmt.Sprintf("%T", err), Detail: err.Error(), Chain: unwrapChain(err)}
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
