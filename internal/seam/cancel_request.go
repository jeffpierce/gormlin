package seam

import (
	"context"
	"errors"
)

// CancelRequest is the context cause of a cancellation somebody asked for: the
// operator's Stop, an agent's or a Jobs control's cancel, a stop_run. Whoever
// cancels a context on request cancels it with this value
// (context.CancelCauseFunc), so every layer under that context can tell a
// requested cancel from one nobody asked for (host shutdown, a deadline, a
// parent failing, a dropped connection) by reading context.Cause, never by
// matching "context canceled" text.
//
// Every field is host-controlled, body-safe text: an actor id, a fixed via
// name and a fixed reason. Never tool arguments or provider text.
type CancelRequest struct {
	// Actor is who asked: CancelActorOperator, an agent principal such as
	// "agent:prime:main", or a DAG run ("dag_run:<run id>").
	Actor string
	// Via is the control that carried the request, such as "message.cancel",
	// "dag.stop_run" or "child.turn_stop".
	Via string
	// Reason is the fixed, body-safe sentence the owning layer already records
	// (message.CancellationCause).
	Reason string
	// Cause is the owning layer's own typed cause, kept so errors.As on it
	// still works through the request.
	Cause error
}

// CancelActorOperator names the person at the keyboard.
const CancelActorOperator = "operator"

// CancelActorUnattributed is recorded when the caller named nobody. It is
// still a requested cancel; the gap is visible instead of blamed on the
// operator.
const CancelActorUnattributed = "unattributed"

func (r CancelRequest) Error() string { return r.Describe() }

// Unwrap returns the owning layer's typed cause.
func (r CancelRequest) Unwrap() error { return r.Cause }

// Is makes a request read as context.Canceled: net/http and other callers
// return context.Cause(ctx) itself, and a requested cancel must still be
// classified as a cancellation there, never as a failure.
func (r CancelRequest) Is(target error) bool { return target == context.Canceled }

// Describe is the one sentence a receipt shows: who cancelled, how, and why.
func (r CancelRequest) Describe() string {
	actor := r.Actor
	if actor == "" {
		actor = CancelActorUnattributed
	}
	s := "cancelled by " + actor
	if r.Via != "" {
		s += " via " + r.Via
	}
	if r.Reason != "" {
		s += ": " + r.Reason
	}
	return s
}

// RequestedCancelOf reports the request that cancelled ctx. It is false while
// ctx is live, and for a context cancelled without a CancelRequest cause.
func RequestedCancelOf(ctx context.Context) (CancelRequest, bool) {
	if ctx == nil || ctx.Err() == nil {
		return CancelRequest{}, false
	}
	return RequestedCancelIn(context.Cause(ctx))
}

// RequestedCancelIn finds a CancelRequest in err's chain.
func RequestedCancelIn(err error) (CancelRequest, bool) {
	var r CancelRequest
	if err != nil && errors.As(err, &r) {
		return r, true
	}
	return CancelRequest{}, false
}

// CancelActor is who is issuing a cancel from this context, and through
// which control. A control surface sets it before it calls a cancel; the
// cancelling layer reads it into the CancelRequest it cancels with.
type CancelActor struct {
	Actor string
	Via   string
}

type cancelActorKey struct{}

// WithCancelActor marks ctx as issuing cancels on behalf of actor via via.
func WithCancelActor(ctx context.Context, actor, via string) context.Context {
	return context.WithValue(ctx, cancelActorKey{}, CancelActor{Actor: actor, Via: via})
}

// CancelActorFrom returns the actor WithCancelActor recorded on ctx. Without
// one it falls back to the writer stamp's principal (an agent's tool call),
// and reports false when neither names anybody.
func CancelActorFrom(ctx context.Context) (CancelActor, bool) {
	if ctx == nil {
		return CancelActor{}, false
	}
	if a, ok := ctx.Value(cancelActorKey{}).(CancelActor); ok && a.Actor != "" {
		return a, true
	}
	if w, ok := WriterFrom(ctx); ok && w.Principal != "" {
		return CancelActor{Actor: w.Principal, Via: "agent_tool_call"}, true
	}
	return CancelActor{}, false
}
