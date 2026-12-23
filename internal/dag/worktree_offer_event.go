package dag

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// offerEnd is how one worktree offer ended, from its two outcomes: what the
// review authority kept, and whether the DAG then saved that on the attempt.
// The review side persists first, so a DAG save that is busy or fails leaves a
// proposal (or a discarded worktree) in place; the event must say so rather
// than report no effect, because the next pass re-offers this attempt and the
// review authority hands back the proposal it already holds.
type offerEnd struct {
	review  string // proposal_saved, discarded, failed, refused, not_attempted
	dagSave string // saved, already_recorded, busy, unknown, failed
	outcome seam.UnitOutcome
	effect  seam.EffectState
	cause   seam.Cause
	// offerCause is the offer's own failure when the DAG save failed too and
	// so took the event's cause: neither stage's cause is dropped.
	offerCause seam.Cause
	// unit is the offer's own unit, ended once its admission notice is released.
	unit *diag.Unit
}

// causeOfferAuthority is offerOne's refusal before any review or git call:
// no offerer, run base or child admission, so nothing external was written.
const causeOfferAuthority = "worktree_offer_authority"

func offerNotAttempted(err error) bool {
	var typedErr seam.TypedError
	return errors.As(err, &typedErr) && typedErr.UnderlyingCause.Type == causeOfferAuthority
}

func offerRefusedForRunOwner(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/review" && typed.UnderlyingCause.Type == "changeset_too_large"
}

func classifyOffer(state string, proposal seam.OpaqueID, offerCause error, saved bool, saveErr error) offerEnd {
	var e offerEnd
	reviewEffect := seam.EffectUnknown // a failed offer or discard may have begun
	switch {
	case state == "offered" && proposal != "":
		e.review, reviewEffect = "proposal_saved", seam.EffectCommitted
	case state == "empty":
		e.review, reviewEffect = "discarded", seam.EffectCommitted
	case state == "retained_dirty":
		e.review, reviewEffect = "nothing_to_review", seam.EffectCommitted
	case offerNotAttempted(offerCause):
		e.review, reviewEffect = "not_attempted", seam.EffectNone
	default:
		e.review = "failed"
	}
	e.effect = reviewEffect
	switch {
	case saveErr != nil:
		switch {
		case writeUnconfirmed(saveErr):
			e.dagSave = "unknown" // checked first: contention also matches it
			if e.effect == seam.EffectNone {
				e.effect = seam.EffectUnknown // the DAG's record of the failure may have landed
			}
		case admissionNeedsReconciliation(saveErr):
			e.dagSave = "busy"
		default:
			e.dagSave = "failed"
		}
		e.outcome, _ = unitEnd(saveErr)
		e.cause = diagnosticUnitCause(seam.PhaseCommit, saveErr)
	case !saved:
		// Another pass recorded this attempt's offer first.
		e.dagSave, e.outcome = "already_recorded", seam.UnitOutcomeSuperseded
	default:
		e.dagSave = "saved"
		if offerCause != nil {
			e.outcome = seam.UnitOutcomeFailed
			if offerRefusedForRunOwner(offerCause) {
				e.review, e.outcome, e.effect = "refused", seam.UnitOutcomeRefused, seam.EffectNone
			}
		}
		if e.review == "not_attempted" {
			e.effect = seam.EffectCommitted // only the DAG's record of the failure
		}
	}
	if offerCause != nil {
		if c := diagnosticUnitCause(seam.PhaseReconciliation, offerCause); e.cause.IsZero() {
			e.cause = c
		} else {
			e.offerCause = c
		}
	}
	return e
}

// recordedFailure reports whether the DAG saved the record of an offer that
// failed or was never attempted: a save, but no changeset for the operator.
func (e offerEnd) recordedFailure() bool {
	return e.dagSave == "saved" && (e.review == "failed" || e.review == "not_attempted")
}

func (e offerEnd) runOwnerRefusal() bool { return e.review == "refused" }

// reviewKept reports whether the review authority kept a proposal or discard.
func (e offerEnd) reviewKept() bool {
	return e.review == "proposal_saved" || e.review == "discarded"
}

// apply records e on u. An unset outcome is left to diag (completed when the
// unit returned nil, failed when it returned the save error).
func (e offerEnd) apply(u *diag.Unit) {
	u.Set("review_offer", e.review)
	u.Set("dag_save", e.dagSave)
	if e.outcome != seam.UnitOutcomeUnset {
		u.SetOutcome(e.outcome)
	}
	u.SetEffect(e.effect)
	cause := e.cause
	if c := e.offerCause; !c.IsZero() {
		// The offer's closed identity goes on fields; its text joins the
		// event cause's chain, which diag bounds and redacts like the rest.
		u.Set("offer_cause_type", c.Type)
		if c.Code != "" {
			u.Set("offer_cause_code", string(c.Code))
		}
		cause.Chain = append(append([]string(nil), cause.Chain...), "offer: "+c.Detail)
	}
	if !cause.IsZero() {
		u.SetCause(cause)
	}
}
