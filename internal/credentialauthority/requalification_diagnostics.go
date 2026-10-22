package credentialauthority

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateRequalificationPlan(plan ActivationPlan) error {
	if !plan.RequalifyCurrent {
		return nil
	}
	target := plan.Target
	if plan.Enroll != nil || plan.Replace != nil || plan.Register != nil {
		return conflictFailure("requalify_mutation_combination")
	}
	if !bounded(target.SourceID, maxText) || target.ExpectedSourceRevision <= 0 ||
		target.ExpectedReferenceRevision <= 0 || target.ExpectedGrantRevision <= 0 ||
		target.ExpectedGeneration == nil || target.HistoricalGeneration != nil {
		return validationFailure("requalify_fences_required")
	}
	if plan.forceNewSubject {
		return conflictFailure("requalify_subject_replacement")
	}
	return nil
}

// logRequalificationFailure emits only bounded identity and typed cause data:
// the exact reference/account/source, the fences, the hold identity, and the
// typed cause. Never a locator, fingerprint, subject value or credential.
//
// It used to return early unless plan.RequalifyCurrent, which is false for every
// plan on an ordinary cold start — so the one diagnostic that names the
// offending reference never fired in exactly the case an operator has to
// diagnose, and finding out that a token refresh had held startup required
// reading prepare_observe.go. Every preparation failure is now recorded: Warn
// for an explicit requalification, which the operator asked for, and Debug for
// an ordinary plan, where one line per held reference on a cold start is the
// receipt and not noise.
func (a *Authority) logRequalificationFailure(plan ActivationPlan, generation int64, err error) {
	if a == nil || a.log == nil {
		return
	}
	cause, code, holdID := "unknown", "", ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause, code = safeLogID(typed.UnderlyingCause.Type), string(typed.Code)
	} else if err != nil {
		cause = fmt.Sprintf("%T", err)
	}
	var authority *AuthorityError
	if errors.As(err, &authority) && authority != nil && authority.HoldInfo != nil {
		holdID = safeLogID(authority.HoldInfo.ID)
	}
	expectedGeneration := int64(0)
	if plan.Target.ExpectedGeneration != nil {
		expectedGeneration = *plan.Target.ExpectedGeneration
	}
	action, message := "activate", "credential preparation rejected"
	if plan.RequalifyCurrent {
		action, message = "requalify", "credential requalification rejected"
	}
	args := []any{
		"action", action, "credential_reference_id", safeLogID(plan.Target.ReferenceID),
		"account_id", safeLogID(plan.Target.AccountID), "source_id", safeLogID(plan.Target.SourceID),
		"config_revision", safeLogID(plan.ConfigRevision.String()),
		"expected_source_revision", plan.Target.ExpectedSourceRevision,
		"expected_reference_revision", plan.Target.ExpectedReferenceRevision,
		"expected_grant_revision", plan.Target.ExpectedGrantRevision,
		"expected_generation", expectedGeneration, "generation", generation,
		// The historical pin is the fence that turns a rotated credential into a
		// hold, so whether it was set is the first thing to read here.
		"historical_pinned", plan.Target.HistoricalGeneration != nil,
		"error_code", code, "cause_type", cause, "hold_id", holdID,
	}
	if plan.RequalifyCurrent {
		a.log.Warn(message, args...)
		return
	}
	a.log.Debug(message, args...)
}
