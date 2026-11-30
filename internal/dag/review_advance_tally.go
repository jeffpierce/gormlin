package dag

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// advanceTally is what one review advance pass did, so its event states both
// what it saved and what failed or may have landed. The pass keeps going
// after a step or hold fails; only a yield (contention, or a write it could
// not confirm) stops it.
type advanceTally struct {
	unit                     *diag.Unit
	admitted, held, reserved int // reserved: steps that failed after their reservation saved
	// recorded is the first definite failure the pass swallowed: a step that
	// failed after its reservation saved, a step that failed before it for any
	// reason but a refusal or a yield, or a fallback hold that did not save.
	recorded error
	// uncertain is the first write the pass could not confirm, from a step or
	// a hold. It keeps the pass's effect unknown.
	uncertain error
}

// step counts one step's end and reports whether it yielded.
func (t *advanceTally) step(reached admissionReached, err error) (yield bool) {
	if err == nil {
		t.admitted++
		t.unit.Count("steps_admitted", 1)
		return false
	}
	yield = admissionNeedsReconciliation(err)
	if reached > admissionNothing {
		t.reserved++
		t.unit.Count("steps_failed_after_reservation", 1)
	}
	switch {
	case writeUnconfirmed(err): // checked first: contention also matches it
		t.unit.Count("steps_unconfirmed", 1)
		t.uncertain = firstErr(t.uncertain, err)
	case yield:
		t.unit.Count("steps_yielded", 1)
	case reached > admissionNothing:
		t.recorded = firstErr(t.recorded, err)
	case routineRefusal(err):
		t.unit.Count("steps_refused", 1)
	default:
		t.unit.Count("steps_failed", 1)
		t.recorded = firstErr(t.recorded, err)
	}
	return yield
}

// routineRefusal is validation saying no (refused or held), not a failure.
func routineRefusal(err error) bool {
	outcome, _ := unitEnd(err)
	return outcome == seam.UnitOutcomeRefused || outcome == seam.UnitOutcomeHeld
}

func firstErr(kept, err error) error {
	if kept != nil {
		return kept
	}
	return err
}

// hold counts one fallback hold's end.
func (t *advanceTally) hold(ok bool, err error) {
	if ok {
		t.held++
		t.unit.Count("holds_saved", 1)
	}
	if err == nil {
		return
	}
	t.unit.Count(unsavedCount("holds", err), 1)
	if writeUnconfirmed(err) {
		t.uncertain = firstErr(t.uncertain, err)
	} else {
		t.recorded = firstErr(t.recorded, err)
	}
}

func (t *advanceTally) committed() bool { return t.admitted > 0 || t.held > 0 || t.reserved > 0 }

// finish states a pass that ran every step.
func (t *advanceTally) finish(steps int) {
	switch {
	case steps == 0:
		t.unit.SetOutcome(seam.UnitOutcomeNoop)
		t.unit.SetEffect(seam.EffectNone)
	case t.committed():
		t.unit.SetEffect(seam.EffectCommitted)
	default:
		t.unit.SetEffect(seam.EffectNone)
	}
}

// settle ends the pass with err, what it returned. A swallowed failure is the
// cause even when the pass returned nil or later yielded (later_yield marks a
// routine yield after it); an unconfirmed write anywhere in the pass leaves
// its effect unknown, whatever the cause.
func (t *advanceTally) settle(err error) {
	cause, phase := err, seam.PhaseReconciliation
	if first := firstErr(t.recorded, t.uncertain); first != nil && (err == nil || admissionNeedsReconciliation(err)) {
		if err != nil && err != first && !writeUnconfirmed(err) {
			t.unit.Set("later_yield", true)
		}
		cause, phase = first, seam.PhaseCommit
	}
	settlePass(t.unit, phase, t.committed(), cause)
	if t.uncertain != nil || writeUnconfirmed(err) {
		t.unit.SetEffect(seam.EffectUnknown)
	}
}
