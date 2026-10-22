package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const policyRulingDefaultPageSize = 25
const policyRulingMaxPageSize = 100

type policyRulingQueryer interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

type policyRulingRead struct {
	command seam.PolicyParkRulingCommand
	receipt seam.PolicyParkRulingReceipt
	owner   policyParkOwner
	digest  string
}

func (s *Store) ReadPolicyParkRuling(ctx context.Context, principal, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	if s == nil || s.ledger == nil || principal == "" || commandID == "" {
		return seam.PolicyParkRulingReceipt{}, journalError(seam.CodeProtocolUnqualified, "policy_ruling_read_identity", "A conversation principal and ruling command are required.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PolicyParkRulingReceipt{}, err
	}
	defer tx.Close()
	if err = requirePolicyRulingPrincipal(ctx, tx, principal); err != nil {
		return seam.PolicyParkRulingReceipt{}, err
	}
	r, err := readPolicyRulingTx(ctx, tx, principal, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.PolicyParkRulingReceipt{}, catalogError(seam.CodeConversationMissing, "policy_ruling_missing", "The policy park ruling is no longer available.")
	}
	return r.receipt, err
}

func (s *Store) ReadPolicyRulingWork(ctx context.Context, principal, commandID seam.OpaqueID) (PolicyRulingWork, error) {
	if s == nil || s.ledger == nil || principal == "" || commandID == "" {
		return PolicyRulingWork{}, journalError(seam.CodeProtocolUnqualified, "policy_ruling_work_identity", "A conversation principal and ruling command are required.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return PolicyRulingWork{}, err
	}
	defer tx.Close()
	if err = requirePolicyRulingPrincipal(ctx, tx, principal); err != nil {
		return PolicyRulingWork{}, err
	}
	r, err := readPolicyRulingTx(ctx, tx, principal, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return PolicyRulingWork{}, catalogError(seam.CodeConversationMissing, "policy_ruling_missing", "The policy park ruling is no longer available.")
	}
	if err != nil {
		return PolicyRulingWork{}, err
	}
	return policyRulingWork(r), nil
}

type PolicyRulingWork struct {
	Command       seam.PolicyParkRulingCommand `json:"command"`
	Receipt       seam.PolicyParkRulingReceipt `json:"receipt"`
	ConfigCommand *seam.ConfigApplyCommand     `json:"config_command,omitempty"`
}

func (s *Store) ReadPendingPolicyRulings(ctx context.Context, principal, afterCommandID seam.OpaqueID, limit int) ([]PolicyRulingWork, bool, error) {
	if s == nil || s.ledger == nil || principal == "" {
		return nil, false, journalError(seam.CodeProtocolUnqualified, "policy_ruling_page_identity", "A conversation principal is required.")
	}
	if limit == 0 {
		limit = policyRulingDefaultPageSize
	}
	if limit < 1 || limit > policyRulingMaxPageSize {
		return nil, false, journalError(seam.CodeProtocolUnqualified, "policy_ruling_page_limit", "The policy ruling page size is outside its supported range.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Close()
	if err = requirePolicyRulingPrincipal(ctx, tx, principal); err != nil {
		return nil, false, err
	}
	rows, err := tx.Query(ctx, `SELECT command_id FROM conversation_policy_rulings r WHERE principal_id=? AND action='raise'
		AND (state='pending' OR (state='superseded' AND config_receipt_id IS NULL AND EXISTS
		 (SELECT 1 FROM configuration_actions a WHERE a.command_id=r.config_command_id)))
		AND command_id>? ORDER BY command_id LIMIT ?`,
		string(principal), string(afterCommandID), limit+1)
	if err != nil {
		return nil, false, err
	}
	ids := make([]seam.OpaqueID, 0, limit+1)
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, false, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, false, err
	}
	if closeErr != nil {
		return nil, false, closeErr
	}
	hasMore := len(ids) > limit
	if hasMore {
		ids = ids[:limit]
	}
	items := make([]PolicyRulingWork, 0, len(ids))
	for _, id := range ids {
		r, readErr := readPolicyRulingTx(ctx, tx, principal, id)
		if readErr != nil {
			return nil, false, readErr
		}
		if r.receipt.Action != seam.PolicyParkRaise || (r.receipt.State != "pending" && r.receipt.State != "superseded") {
			return nil, false, policyParkMalformed("pending_policy_ruling_changed_in_snapshot", nil)
		}
		items = append(items, policyRulingWork(r))
	}
	return items, hasMore, nil
}

func readPolicyRulingTx(ctx context.Context, q policyRulingQueryer, principal, commandID seam.OpaqueID) (policyRulingRead, error) {
	var out policyRulingRead
	var storedPrincipal, parkID, operationID, action, commandRaw, ownerRaw, state, terminalOutcome, digest, created, updated, cause string
	var configID, configReceiptID, authorizedID, replacementID sql.NullString
	err := q.QueryRow(ctx, `SELECT principal_id,park_id,operation_id,action,request_digest,command_json,owner_json,state,
		terminal_outcome,config_command_id,config_receipt_id,authorized_attempt_id,replacement_park_id,cause,created_at,updated_at
		FROM conversation_policy_rulings WHERE command_id=?`, string(commandID)).Scan(&storedPrincipal, &parkID, &operationID, &action,
		&digest, &commandRaw, &ownerRaw, &state, &terminalOutcome, &configID, &configReceiptID, &authorizedID, &replacementID, &cause, &created, &updated)
	if err != nil {
		return out, err
	}
	if storedPrincipal != string(principal) {
		return out, catalogError(seam.CodeAttachmentStale, "policy_ruling_principal_mismatch", "The policy park ruling belongs to a different conversation principal.")
	}
	if json.Unmarshal([]byte(commandRaw), &out.command) != nil || json.Unmarshal([]byte(ownerRaw), &out.owner) != nil ||
		out.command.CommandID != commandID || out.command.ParkID != seam.OpaqueID(parkID) || string(out.command.Action) != action || out.owner.PrincipalID != principal {
		return out, policyParkMalformed("policy_ruling_command_invalid", nil)
	}
	if err = validatePolicyRulingCommand(out.command); err != nil {
		return out, policyParkMalformed("policy_ruling_command_invalid", err)
	}
	actualDigest, _, err := policyRulingCommandDigest(principal, out.command)
	if err != nil || actualDigest != digest {
		return out, policyParkMalformed("policy_ruling_digest_mismatch", err)
	}
	parkOwner, parkOperation, parkView, err := verifyHistoricalPolicyPark(ctx, q, seam.OpaqueID(parkID), principal)
	if err != nil {
		return out, err
	}
	if parkOperation != seam.OpaqueID(operationID) || !sameJSON(parkOwner, out.owner) {
		return out, policyParkMalformed("policy_ruling_source_mismatch", nil)
	}
	if out.command.Action == seam.PolicyParkRaise {
		if err = validatePolicyRulingRaise(out.command.Raise, parkView); err != nil {
			return out, policyParkMalformed("policy_ruling_raise_source_invalid", err)
		}
	}
	createdAt, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return out, policyParkMalformed("policy_ruling_created_at_invalid", err)
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return out, policyParkMalformed("policy_ruling_updated_at_invalid", err)
	}
	if !validPolicyRulingState(state) || (action == string(seam.PolicyParkRaise) && !configID.Valid) ||
		(action != string(seam.PolicyParkRaise) && configID.Valid) || (configReceiptID.Valid && !configID.Valid) {
		return out, policyParkMalformed("policy_ruling_state_invalid", nil)
	}
	out.digest = digest
	out.receipt = seam.PolicyParkRulingReceipt{CommandID: commandID, ParkID: seam.OpaqueID(parkID), OperationID: seam.OpaqueID(operationID),
		Action: seam.PolicyParkAction(action), State: state, TerminalOutcome: terminalOutcome, Cause: cause, CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC()}
	if configID.Valid {
		out.receipt.ConfigCommandID = seam.OpaqueID(configID.String)
	}
	if authorizedID.Valid {
		out.receipt.AuthorizedAttemptID = seam.OpaqueID(authorizedID.String)
	}
	if replacementID.Valid {
		out.receipt.ReplacementParkID = seam.OpaqueID(replacementID.String)
	}
	if configReceiptID.Valid {
		var raw string
		if err = q.QueryRow(ctx, `SELECT receipt_json FROM configuration_actions WHERE command_id=? AND receipt_id=? AND source='policy_park_ruling'`, configID.String, configReceiptID.String).Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return out, policyParkMalformed("policy_ruling_config_receipt_missing", err)
			}
			return out, err
		}
		var receipt seam.ConfigApplyReceipt
		if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.CommandID != out.receipt.ConfigCommandID || receipt.ReceiptID != seam.OpaqueID(configReceiptID.String) {
			return out, policyParkMalformed("policy_ruling_config_receipt_invalid", nil)
		}
		out.receipt.ConfigReceipt = &receipt
	}
	return out, nil
}

func policyRulingWork(r policyRulingRead) PolicyRulingWork {
	command := r.command
	command.Endpoint = r.owner.Endpoint
	out := PolicyRulingWork{Command: command, Receipt: r.receipt}
	if command.Action == seam.PolicyParkRaise {
		endpoint := r.owner.Endpoint
		out.ConfigCommand = &seam.ConfigApplyCommand{CommandID: r.receipt.ConfigCommandID, ExpectedRevision: command.ObservedConfigRevision,
			Patch: *command.Raise, Source: "policy_park_ruling", Endpoint: &endpoint}
	}
	return out
}

func validPolicyRulingState(state string) bool {
	switch state {
	case "pending", "ready", "resuming", "resumed", "still_held", "cancel_requested", "cancelled", "superseded", "failed", "settled":
		return true
	default:
		return false
	}
}

func requirePolicyRulingPrincipal(ctx context.Context, q policyRulingQueryer, principal seam.OpaqueID) error {
	var actual string
	if err := q.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&actual); err != nil {
		return err
	}
	if actual == "" || actual != string(principal) {
		return catalogError(seam.CodeAttachmentStale, "policy_ruling_principal_mismatch", "The policy park principal no longer matches this conversation catalog.")
	}
	return nil
}
