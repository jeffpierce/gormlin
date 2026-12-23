package dagcontrol

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The paths actFirst takes before the stop fence is saved (cancel_deliver.go).
const (
	stopPathStartupFence  = "startup_fence"   // the message registry is not started: no child is asked
	stopPathNoChildTarget = "no_child_target" // no live child to ask
	stopPathActFirst      = "act_first"       // live children are asked to stop first
)

// stopDelivery is what actFirst did for one stop before the fence was saved.
type stopDelivery struct {
	path     string
	started  int             // stops this call started; one already in flight is not counted
	deferred int             // stops this call did not start because the Service is closing
	asked    []seam.OpaqueID // the attempts of the started stops
	done     chan struct{}   // closed when the started stops have answered
}

// childDelivery names what this call asked of the children: none, requested
// (it started at least one stop), deferred (it started none because the
// Service is closing, and at least one live child was not asked), or
// already_in_flight (every live child was already being stopped by an earlier
// call).
func (d stopDelivery) childDelivery() string {
	switch {
	case d.started > 0:
		return "requested"
	case d.deferred > 0:
		return "deferred"
	case d.path == stopPathActFirst:
		return "already_in_flight"
	}
	return "none"
}

// noteDeferredStops records, once the fence outcome is known, the stops this
// control did not start because the Service was closing. A saved fence does not
// always queue a child delivery: the store can settle the cancel itself, as it
// does for an attempt in transient retry wait (dag/control.go), or save it with
// no work origin to deliver to. So the receipt promises only what the startup
// sweep does, which is to retry any cancellation still pending. An unsaved fence
// leaves nothing to retry, and the control's own remedy says so.
func noteDeferredStops(unit *diag.Unit, d stopDelivery, fence string) {
	if d.deferred == 0 {
		return
	}
	unit.Set("stops_deferred", d.deferred)
	unit.Set("deferred_by", "service_closing")
	if fence == "saved" || fence == "already_recorded" {
		unit.Set("deferred_effect", "the startup sweep retries any cancellation still pending")
	}
}

// settleControl records how one control ended once the store answered. It
// keeps apart the two things a stop does: asking the children to stop
// (child_delivery) and saving the fence (fence). Only a store write that
// recorded something new is committed: an already_* disposition is a repeat
// that the store answered from what it already had.
func settleControl(unit *diag.Unit, out seam.DAGMutation, err error, stopping bool, d stopDelivery) {
	if stopping {
		unit.Set("child_delivery", d.childDelivery())
	}
	if err != nil {
		settleControlFailure(unit, err, stopping, d)
		return
	}
	unit.Set("attempt_id", out.AttemptID)
	unit.Set("receipt_id", out.ReceiptID)
	unit.Set("disposition", out.Disposition)
	if !strings.HasPrefix(out.Disposition, "already_") {
		if stopping {
			unit.Set("fence", "saved")
			noteDeferredStops(unit, d, "saved")
		}
		unit.SetEffect(seam.EffectCommitted) // the store returned the saved control
		return
	}
	if stopping {
		fence := repeatFence(out.Disposition)
		unit.Set("fence", fence)
		noteDeferredStops(unit, d, fence)
	}
	if d.started > 0 {
		// Nothing new was saved, but this call did ask children to stop; their responses are recorded by the
		// background sweep, not by this unit.
		unit.SetEffect(seam.EffectObserved)
		return
	}
	unit.SetOutcome(seam.UnitOutcomeNoop)
	unit.SetEffect(seam.EffectNone)
}

// repeatFence names the fence of a stop the store answered as a repeat. An
// already_terminal run or superseded attempt is answered without saving any
// fence (dag/run_stop.go, dag/control.go); an already_stopping or
// already_cancelling one was fenced by the earlier control.
func repeatFence(disposition string) string {
	if disposition == "already_terminal" {
		return "not_written"
	}
	return "already_recorded"
}

func settleControlFailure(unit *diag.Unit, err error, stopping bool, d stopDelivery) {
	if !stopping {
		settleFailed(unit, err, seam.EffectUnknown)
		return
	}
	if unconfirmedWrite(err) {
		unit.Set("fence", "unconfirmed") // the store attempted the fence write and could not read it back
		noteDeferredStops(unit, d, "unconfirmed")
	} else {
		unit.Set("fence", "not_saved")
		noteDeferredStops(unit, d, "not_saved")
	}
	if d.started > 0 {
		// This call asked children to stop before the store answered, so their stops may already have taken
		// effect even when the store refused the fence: partial, never refused with no effect.
		unit.SetOutcome(seam.UnitOutcomePartial)
		unit.SetEffect(seam.EffectUnknown)
		unit.SetCause(causeOf(err))
		if unconfirmedWrite(err) {
			unit.Set("store_write", "unconfirmed")
			unit.Set("remedy", "the fence write could not be confirmed; query the run before repeating the control")
			return
		}
		if refusal(err) {
			unit.Set("refused_by", "store")
			unit.Set("remedy", "children were asked to stop but the store refused the fence; query the run before repeating the control")
			return
		}
		unit.Set("remedy", "repeat the control to retry saving the fence")
		return
	}
	if refusal(err) {
		settleFailed(unit, err, seam.EffectUnknown) // refused before this call asked any child: no effect
		return
	}
	// No child was asked by this call: the save failed and nothing else happened here, unless the write
	// itself may have landed.
	if unconfirmedWrite(err) {
		unit.Set("remedy", "the fence write could not be confirmed; query the run before repeating the control")
	} else {
		unit.Set("remedy", "repeat the control to retry saving the fence")
	}
	settleFailed(unit, err, seam.EffectUnknown)
}

// settleFailed names a failed control's outcome: refused, with no effect,
// when the authority declined it as asked; otherwise the outcome is derived
// from the error (failed, timeout, cancelled) and effect is what the caller
// can vouch for. The cause is the typed cause of err.
//
// A write the store attempted and could not confirm is neither: outcome and
// effect are unknown, whatever effect the caller passed, because the write may
// have landed.
func settleFailed(unit *diag.Unit, err error, effect seam.EffectState) {
	if unconfirmedWrite(err) {
		unit.SetOutcome(seam.UnitOutcomeUnknown)
		unit.SetEffect(seam.EffectUnknown)
		unit.Set("store_write", "unconfirmed")
		unit.SetCause(causeOf(err))
		return
	}
	if refusal(err) {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		effect = seam.EffectNone
	}
	unit.SetEffect(effect)
	unit.SetCause(causeOf(err))
}

// noteActFirstWaitExceeded records a Stop whose children did not all answer
// within actFirstWait. Not a failure: the stops keep running, the fence is
// saved anyway and the background sweep records their responses. The control
// event is marked durable, so this slow stop reaches the retained log at the
// default floor (the WARN line it replaced did) without becoming a Recent
// problems row, since the operator has nothing to do.
func noteActFirstWaitExceeded(unit *diag.Unit) {
	unit.Set("act_first_wait_exceeded_ms", actFirstWait.Milliseconds())
	unit.MarkDurable()
}
