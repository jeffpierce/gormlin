package diag

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A cancelled unit is one of two things, and its event says which:
//
//   - a requested cancel (the operator's Stop, an agent's or a Jobs control's
//     cancel, a stop_run): the context the unit started under was cancelled
//     with a seam.CancelRequest. Nothing broke; the event is an INFO receipt
//     (never must-record, so no parent names it as a failure), naming who
//     cancelled (cancel_requested_by) and through what (cancel_via), with
//     its effect as observed.
//   - a cancel nobody requested (a parent failing, a dropped connection, a
//     cancel with no recorded cause): its level is the one its outcome and
//     effect give it, and the event names what is known about the cause
//     (cancel_requested=false, context_cause) instead of a bare
//     "context canceled".
//
// Host shutdown keeps its own classification (unitSeverity).

// requestedCancel reports the request that cancelled this unit's context, for
// a unit that ended cancelled.
func (u *Unit) requestedCancel(outcome seam.UnitOutcome, panicked bool) (seam.CancelRequest, bool) {
	if panicked || outcome != seam.UnitOutcomeCancelled {
		return seam.CancelRequest{}, false
	}
	if req, ok := seam.RequestedCancelOf(u.ctx); ok {
		return req, true
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cancelReq != nil {
		return *u.cancelReq, true
	}
	return seam.CancelRequest{}, false
}

// NoteCancelRequest records the request that cancelled the work this unit
// owns, when the unit's own context is not the one the request cancelled (a
// turn whose dispatch context was cancelled). The first request wins. It
// changes the event only if the unit ends cancelled.
func (u *Unit) NoteCancelRequest(req seam.CancelRequest) {
	if u == nil {
		return
	}
	u.mu.Lock()
	if u.cancelReq == nil {
		u.cancelReq = &req
	}
	u.mu.Unlock()
}

// contextEnded reports whether the unit's own context was cancelled: only
// then can an unrequested cancel be named from it.
func (u *Unit) contextEnded() bool { return u.ctx != nil && u.ctx.Err() != nil }

// requestedCancelCause is the cause of a requested cancel: a specific cause
// the producer recorded, with the request added to its chain; otherwise (none,
// or only the bare context error) the request itself, keeping that error's
// text beneath it.
func requestedCancelCause(c seam.Cause, req seam.CancelRequest) seam.Cause {
	if !c.IsZero() && !bareContextCancel(c) {
		c.Chain = append(c.Chain, req.Describe())
		return c
	}
	out := seam.Cause{Code: seam.CodeCancelled, Source: "cancel_request", Type: "cancel_requested",
		Phase: seam.PhaseCancellation, Detail: req.Describe()}
	if c.Detail != "" {
		out.Chain = append([]string{c.Detail}, c.Chain...)
	}
	return out
}

// bareContextCancel: a cause that says only that a context was cancelled.
func bareContextCancel(c seam.Cause) bool {
	return c.Type == "context_cancelled" || c.Type == "canceled"
}

// cancelFields are the fields a cancelled unit adds to its event.
func (u *Unit) cancelFields(req seam.CancelRequest, requested bool) []slog.Attr {
	if requested {
		return []slog.Attr{slog.Bool("cancel_requested", true),
			slog.String("cancel_requested_by", boundText(orUnattributed(req.Actor), maxKeyBytes*2)),
			slog.String("cancel_via", boundText(req.Via, maxKeyBytes))}
	}
	return []slog.Attr{slog.Bool("cancel_requested", false), slog.String("context_cause", u.contextCause())}
}

// contextCause names what ended an unrequested cancel, as far as this unit
// can see it.
func (u *Unit) contextCause() string {
	switch {
	case u.ctx == nil || u.ctx.Err() == nil:
		return "the unit's own context is live; work below it was cancelled"
	case context.Cause(u.ctx) == context.Canceled:
		return "the context was cancelled with no recorded cause and no cancel request"
	}
	return safeText(context.Cause(u.ctx).Error(), maxDetailBytes)
}

// unrequestedCancelCause names the cause of a cancel nobody asked for, when
// the producer recorded none or only the bare context error.
func (u *Unit) unrequestedCancelCause(c seam.Cause) seam.Cause {
	if !c.IsZero() && !bareContextCancel(c) {
		return c
	}
	named := seam.Cause{Code: seam.CodeCancelled, Source: c.Source, Type: "cancel_unrequested",
		Phase: seam.PhaseCancellation, Detail: "Cancelled, and nobody requested it: " + u.contextCause() + "."}
	if named.Source == "" {
		named.Source = "context"
	}
	if c.Detail != "" {
		named.Chain = append([]string{c.Detail}, c.Chain...)
	}
	return named
}

func orUnattributed(actor string) string {
	if actor == "" {
		return seam.CancelActorUnattributed
	}
	return actor
}
