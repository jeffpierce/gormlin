package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// FinalizePolicyAdmissionTx consumes one grant beside its new usage attempt.
// A held replacement is retained atomically; no admission is called a dispatch.
func (s *Store) FinalizePolicyAdmissionTx(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
	qualified, err := s.PreparePolicyAdmissionTx(ctx, tx, view.Attribution, p)
	if err != nil {
		return err
	}
	if !sameJSON(qualified, view.PolicyAuthorization) {
		return policyParkMalformed("policy_admission_authorization_changed", nil)
	}
	var retained string
	if err := tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(view.Attribution.AttemptID)).Scan(&retained); err != nil {
		return err
	}
	var stored seam.UsageAttemptView
	if json.Unmarshal([]byte(retained), &stored) != nil || !sameJSON(stored, view) {
		return policyParkMalformed("policy_admission_attempt_not_retained", nil)
	}
	if qualified == nil || !qualified.ConsumesGrant {
		if view.Outcome == "held" {
			return s.CreatePolicyParkTx(ctx, tx, view, p)
		}
		return nil
	}
	parkState, rulingState, cause := "resuming", "resuming", ""
	var replacement any
	if view.Outcome == "held" {
		parkState, rulingState, cause = "superseded", "still_held", view.Reason
		replacement = string(view.Attribution.AttemptID)
	}
	parkResult, err := tx.Exec(ctx, `UPDATE conversation_policy_parks SET state=?,revision=revision+1,updated_at=? WHERE park_id=? AND state='ready'`,
		parkState, rfc3339Now(), string(qualified.SourceParkID))
	if err != nil {
		return err
	}
	if err = requireOneRulingUpdate(parkResult); err != nil {
		return err
	}
	if view.Outcome == "held" {
		if err = s.CreatePolicyParkTx(ctx, tx, view, p); err != nil {
			return err
		}
	}
	rulingResult, err := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state=?,authorized_attempt_id=?,replacement_park_id=?,cause=?,updated_at=?
		WHERE command_id=? AND state='ready' AND authorized_attempt_id IS NULL`, rulingState, string(view.Attribution.AttemptID), replacement, cause,
		rfc3339Now(), string(qualified.RulingCommandID))
	if err != nil {
		return err
	}
	return requireOneRulingUpdate(rulingResult)
}
