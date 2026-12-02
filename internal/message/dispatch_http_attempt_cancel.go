package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A provider attempt that ended with a message.cancelled terminal and no Go
// error (Codex answers a turn/interrupt this way) is one of three things:
//
//   - the end of a cancel somebody requested: cancelled, and the unit event
//     is the INFO receipt naming who asked (diag unit_cancel.go);
//   - the end of a cancel nobody requested that reached this turn's context
//     (host shutdown, a parent ending): cancelled at the level its effect
//     gives it, naming that context cause;
//   - a cancel the provider made on its own while the turn's context was
//     live: the turn broke, so the attempt fails with a cause that says so.
//
// All three used to read "no completed reply" (ERR-STREAM-TERMINAL-LOST)
// (gormlin_bugs:547).

func (e *providerAttemptEnd) cancelledTerminalOutcome() seam.UnitOutcome {
	if e.ctx != nil && e.ctx.Err() != nil {
		return seam.UnitOutcomeCancelled
	}
	return seam.UnitOutcomeFailed
}

func (e *providerAttemptEnd) cancelledTerminalCause() seam.Cause {
	terminal := "terminal_event_type=" + string(seam.StreamMessageCancelled)
	if req, ok := seam.RequestedCancelOf(e.ctx); ok {
		return seam.Cause{Code: seam.CodeCancelled, Source: "message.provider_attempt", Type: "cancel_requested",
			Phase: seam.PhaseCancellation, Detail: "The provider ended the reply as cancelled after the cancel request (" + req.Describe() + ").",
			Chain: []string{terminal}}
	}
	if e.ctx != nil && e.ctx.Err() != nil {
		return seam.Cause{Code: seam.CodeCancelled, Source: "message.provider_attempt", Type: "cancel_unrequested",
			Phase: seam.PhaseCancellation, Detail: "The provider ended the reply as cancelled after the turn's context ended without a cancel request: " +
				policyText(context.Cause(e.ctx).Error()) + ".",
			Chain: []string{terminal, "cancel_requested=false"}}
	}
	return seam.Cause{Code: seam.CodeStreamTerminalLost, Source: "message.provider_attempt", Type: "provider_cancelled_unrequested",
		Phase: seam.PhaseStream, Detail: "The provider ended the reply as cancelled on its own; nobody requested a cancel, so the turn was lost.",
		Chain: []string{terminal, "cancel_requested=false"}}
}
