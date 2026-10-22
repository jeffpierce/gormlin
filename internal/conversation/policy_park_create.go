package conversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CreatePolicyParkTx persists the message-owned continuation beside the held
// usage attempt. The caller owns the transaction and commits both facts once.
func (s *Store) CreatePolicyParkTx(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	if tx == nil || s == nil || s.ledger == nil || !tx.BelongsTo(s.ledger) {
		return journalError(seam.CodeProtocolUnqualified, "park_transaction_missing", "The policy park transaction is unavailable.")
	}
	if err := validatePolicyParkCheckpoint(preparation.Checkpoint, view); err != nil {
		return err
	}
	var storedRaw string
	if err := tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(view.Attribution.AttemptID)).Scan(&storedRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return policyParkMalformed("usage_attempt_missing", err)
		}
		return err
	}
	if len(storedRaw) > maxJournalPayload {
		return policyParkMalformed("usage_projection_oversize", nil)
	}
	var stored seam.UsageAttemptView
	if err := json.Unmarshal([]byte(storedRaw), &stored); err != nil {
		return policyParkMalformed("usage_projection_invalid", err)
	}
	if err := qualifyPolicyParkBoundary(stored, view.Attribution.AttemptID); err != nil {
		return err
	}
	if err := qualifyRetainedRequestDecision(ctx, tx, stored); err != nil {
		return err
	}
	if !samePolicyParkJSON(stored, view) {
		return policyParkMalformed("usage_view_does_not_match_retained_projection", nil)
	}
	var principal string
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return err
	}
	if principal == "" {
		return policyParkMalformed("catalog_principal_missing", nil)
	}
	if s.currentEndpoint == nil || s.currentEndpoint.EndpointID == "" || s.currentEndpoint.PrincipalID != seam.OpaqueID(principal) {
		return catalogError(seam.CodeAttachmentStale, "park_endpoint_missing", "The pending conversation endpoint is no longer current.")
	}
	dispatch, err := qualifyPolicyParkDispatch(ctx, tx, stored, seam.OpaqueID(principal), s.currentEndpoint)
	if err != nil {
		return err
	}
	if dispatch.Owner.ConversationID != stored.Attribution.ConversationID {
		return policyParkMalformed("owner_conversation_mismatch", nil)
	}
	checkpointRaw, err := json.Marshal(preparation.Checkpoint)
	if err != nil {
		return journalError(seam.CodeProtocolUnqualified, "park_checkpoint_invalid", "The policy continuation is invalid.")
	}
	ownerRaw, err := json.Marshal(dispatch.Owner)
	if err != nil || len(ownerRaw) > maxJournalPayload {
		return journalError(seam.CodeProtocolUnqualified, "park_owner_invalid", "The accepted conversation owner is invalid.")
	}
	parkID := stored.Attribution.AttemptID
	var priorPrincipal, priorConversation, priorOperation, priorAttempt, priorState, priorReason, priorCheckpoint, priorOwner string
	var priorRevision int64
	err = tx.QueryRow(ctx, `SELECT principal_id,conversation_id,operation_id,attempt_id,state,reason,revision,checkpoint_json,owner_json
		FROM conversation_policy_parks WHERE park_id=?`, string(parkID)).Scan(&priorPrincipal, &priorConversation, &priorOperation,
		&priorAttempt, &priorState, &priorReason, &priorRevision, &priorCheckpoint, &priorOwner)
	if err == nil {
		if priorPrincipal == principal && priorConversation == string(stored.Attribution.ConversationID) &&
			priorOperation == string(stored.Attribution.OperationID) && priorAttempt == string(parkID) &&
			validPolicyParkState(priorState) && priorReason == stored.Reason && priorRevision >= 1 &&
			bytes.Equal([]byte(priorCheckpoint), checkpointRaw) && bytes.Equal([]byte(priorOwner), ownerRaw) {
			return nil
		}
		return journalError(seam.CodeConversationActionConflict, "park_identity_reused", "This policy hold identity is already retained with different state.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if preparation.ExistingOnly {
		return journalError(seam.CodeProtocolUnqualified, "park_replay_missing", "The original policy hold has no retained park.")
	}
	var activePark string
	err = tx.QueryRow(ctx, `SELECT park_id FROM conversation_policy_parks WHERE operation_id=? AND state IN `+activePolicyParkStatesSQL,
		string(stored.Attribution.OperationID)).Scan(&activePark)
	if err == nil {
		return journalError(seam.CodeConversationBusy, "operation_already_parked", "This accepted operation already has a pending policy hold.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_policy_parks(park_id,principal_id,conversation_id,operation_id,attempt_id,state,reason,revision,checkpoint_json,owner_json,created_at,updated_at)
		VALUES(?,?,?,?,?,'parked',?,1,?,?,?,?)`, string(parkID), principal, string(stored.Attribution.ConversationID),
		string(stored.Attribution.OperationID), string(parkID), stored.Reason, string(checkpointRaw), string(ownerRaw),
		stored.Attribution.AdmittedAt.UTC().Format(time.RFC3339Nano), stored.Attribution.AdmittedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func validatePolicyParkCheckpoint(c seam.PolicyParkCheckpoint, view seam.UsageAttemptView) error {
	if c.SchemaVersion != seam.PolicyParkCheckpointSchema || c.OperationID == "" || c.PendingAttemptID == "" ||
		c.OperationID != view.Attribution.OperationID || c.PendingAttemptID != view.Attribution.AttemptID ||
		(c.Phase != "dispatch" && c.Phase != "context_compaction") ||
		!validPolicyBoundaryDigest(c.BoundaryDigest) ||
		len(c.State) == 0 || !json.Valid(c.State) {
		return journalError(seam.CodeProtocolUnqualified, "park_checkpoint_identity", "The policy continuation is invalid.")
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(c.State, &object) != nil || object == nil {
		return journalError(seam.CodeProtocolUnqualified, "park_checkpoint_state", "The policy continuation must be a JSON object.")
	}
	return nil
}

func validPolicyBoundaryDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(value) == 64 && len(decoded) == 32
}

func samePolicyParkJSON(a, b seam.UsageAttemptView) bool {
	return sameJSON(a, b)
}

func sameJSON(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}
