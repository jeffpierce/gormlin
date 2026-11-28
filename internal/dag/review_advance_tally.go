package dag

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// advanceTally is what one review advance pass did, so its event states both
// what it saved and what failed. The pass keeps going after a step or hold
// fails; only a yield (contention) stops it.
type advanceTally struct {
	unit                     *diag.Unit
	admitted, held, reserved int // reserved: steps that failed after their reservation saved
	// recorded is the first failure the pass swallowed: a step that failed
	// after its reservation saved, or a fallback hold that did not save. It is
	// the pass's cause; it is not returned.
	recorded error
}

// step counts one step's end and reports whether it yielded.
func (t *advanceTally) step(reached admissionReached, err error) (yield bool) {
	if err == nil {
		t.admitted++
		t.unit.Count("steps_admitted", 1)
		return false
	}
	if reached > admissionNothing {
		t.reserved++
		t.unit.Count("steps_failed_after_reservation", 1)
	} else {
		t.unit.Count("steps_refused", 1)
	}
	if admissionNeedsReconciliation(err) {
		return true
	}
	if reached > admissionNothing && t.recorded == nil {
		t.recorded = err
	}
	return false
}

// hold counts one fallback hold's end.
func (t *advanceTally) hold(ok bool, err error) {
	if ok {
		t.held++
		t.unit.Count("holds_saved", 1)
	}
	if err != nil {
		t.unit.Count(unsavedCount("holds", err), 1)
		if t.recorded == nil {
			t.recorded = err
		}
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

// settle ends the pass with err, what it returned. A swallowed failure is one
// an operator must see; a later yield is routine and repeats, so it does not
// replace that cause (later_yield marks it).
func (t *advanceTally) settle(err error) {
	if err == nil || (t.recorded != nil && admissionNeedsReconciliation(err)) {
		if err != nil {
			t.unit.Set("later_yield", true)
		}
		settlePass(t.unit, seam.PhaseCommit, t.committed(), t.recorded)
		return
	}
	settlePass(t.unit, seam.PhaseReconciliation, t.committed(), err)
}
