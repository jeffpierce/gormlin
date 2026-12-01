package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancelRequest is the request a Cancel carries into the target's dispatch
// context (context.Cause), so every layer under it (the provider adapters,
// message.provider_attempt, host_tool.call, tool.call) records a requested
// cancel as cancelled, at INFO, naming who asked (diag unit_cancel.go).
//
// The actor is the one the caller put on ctx (seam.WithCancelActor), or the
// calling agent's principal; a caller that names nobody is recorded as
// unattributed, never as the operator. The default cause, "operator stopped
// the turn", is kept only when the operator asked: anyone else's stop is
// recorded with its own actor (gormlin_bugs:349).
func cancelRequest(ctx context.Context, cause CancellationCause) (seam.CancelRequest, CancellationCause) {
	actor, ok := seam.CancelActorFrom(ctx)
	if !ok {
		actor = seam.CancelActor{Actor: seam.CancelActorUnattributed, Via: "message.cancel"}
	}
	reason := string(cause)
	if cause == CancellationCauseOperatorStop && actor.Actor != seam.CancelActorOperator {
		reason = "stop requested"
		cause = CancellationCause(seam.CancelRequest{Actor: actor.Actor, Via: actor.Via, Reason: reason}.Describe())
	}
	return seam.CancelRequest{Actor: actor.Actor, Via: actor.Via, Reason: reason, Cause: cause}, cause
}

// liveControlActor names who sent a live control: the standing agent whose
// tool call sent it, the operator for a surface request with no calling
// operation, and nobody (unattributed) otherwise.
func liveControlActor(a seam.LiveControlActor) string {
	switch {
	case a.StandingAgentID != "":
		return string(a.StandingAgentID)
	case a.Endpoint != nil && a.OperationID == "":
		return seam.CancelActorOperator
	}
	return seam.CancelActorUnattributed
}
