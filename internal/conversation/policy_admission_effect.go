package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// GuardPolicyEffectTx serializes cancellation against both possible-effect and
// dispatch markers. A cancellation never erases an already retained effect.
func (s *Store) GuardPolicyEffectTx(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView) error {
	if s == nil || !s.policyParksEnabled || tx == nil || !tx.BelongsTo(s.ledger) {
		return policyParkMalformed("policy_effect_owner_invalid", nil)
	}
	if err := s.requireCurrentPolicyExecutorTx(ctx, tx, view.Attribution.OperationID); err != nil {
		return err
	}
	var activeID, state string
	err := tx.QueryRow(ctx, `SELECT park_id,state FROM conversation_policy_parks WHERE operation_id=? AND state IN `+activePolicyParkStatesSQL,
		string(view.Attribution.OperationID)).Scan(&activeID, &state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && state == "cancel_requested" {
		return journalError(seam.CodeCancelled, "policy_park_cancel_requested", "The pending conversation was cancelled.")
	}
	auth := view.PolicyAuthorization
	if err == nil && (auth == nil || !auth.ConsumesGrant || activeID != string(auth.SourceParkID) || state != "resuming") {
		return journalError(seam.CodeConversationBusy, "policy_park_effect_fenced", "The pending conversation is awaiting its policy ruling.")
	}
	if auth == nil {
		return nil
	}
	if err = qualifyRetainedPolicyOverrides(ctx, tx, view); err != nil {
		return err
	}
	if !auth.ConsumesGrant {
		if auth.SendOnce || (auth.Action != seam.PolicyParkRaise && auth.Action != seam.PolicyParkSendOnce) || (len(auth.Overrides) == 0 && auth.Provider == nil) {
			return policyParkMalformed("policy_inherited_permission_invalid", nil)
		}
		return nil
	}
	var parkID, operationID, action, rulingState, attemptID, boundary string
	err = tx.QueryRow(ctx, `SELECT r.park_id,r.operation_id,r.action,r.state,r.authorized_attempt_id,json_extract(p.checkpoint_json,'$.boundary_digest')
		FROM conversation_policy_rulings r JOIN conversation_policy_parks p ON p.park_id=r.park_id WHERE r.command_id=?`, string(auth.RulingCommandID)).
		Scan(&parkID, &operationID, &action, &rulingState, &attemptID, &boundary)
	if err != nil {
		return err
	}
	if parkID != string(auth.SourceParkID) || operationID != string(view.Attribution.OperationID) || attemptID != string(view.Attribution.AttemptID) ||
		boundary != auth.BoundaryDigest || action != string(auth.Action) || auth.SendOnce != (auth.Action == seam.PolicyParkSendOnce) ||
		(rulingState != "resuming" && rulingState != "resumed") {
		return policyParkMalformed("policy_effect_grant_mismatch", nil)
	}
	return nil
}

// ObservePolicyDispatchTx is coupled to usage's real marker write. Grant
// admission alone remains resuming; it cannot manufacture a dispatched outcome.
func (s *Store) ObservePolicyDispatchTx(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView) error {
	if err := s.GuardPolicyEffectTx(ctx, tx, view); err != nil {
		return err
	}
	auth := view.PolicyAuthorization
	if auth == nil || !auth.ConsumesGrant {
		return nil
	}
	if view.EffectAt == nil || view.DispatchedAt == nil || view.FinishedAt != nil {
		return policyParkMalformed("policy_resume_dispatch_marker_missing", nil)
	}
	if _, err := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state='resumed',updated_at=?
		WHERE command_id=? AND state='resuming' AND authorized_attempt_id=?`, rfc3339Now(), string(auth.RulingCommandID), string(view.Attribution.AttemptID)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE conversation_policy_parks SET state='resumed',revision=revision+1,updated_at=? WHERE park_id=? AND state='resuming'`,
		rfc3339Now(), string(auth.SourceParkID))
	return err
}
