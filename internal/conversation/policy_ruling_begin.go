package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BeginPolicyParkRuling(ctx context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	var zero seam.PolicyParkRulingReceipt
	if s == nil || s.ledger == nil || !s.policyParksEnabled {
		return zero, journalError(seam.CodePolicyUnavailable, "policy_park_ruling_unavailable", "Policy park rulings are unavailable.")
	}
	if command.CommandID == "" || command.ParkID == "" || command.Endpoint.PrincipalID == "" {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_park_ruling_identity", "The policy park ruling is invalid.")
	}
	digest, commandRaw, err := policyRulingCommandDigest(command.Endpoint.PrincipalID, command)
	if err != nil {
		return zero, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	prior, priorErr := readPolicyRulingTx(ctx, tx, command.Endpoint.PrincipalID, command.CommandID)
	if priorErr == nil {
		if prior.digest != digest || prior.command.ParkID != command.ParkID || prior.command.Action != command.Action {
			return zero, journalError(seam.CodeConversationActionConflict, "policy_ruling_command_reused", "This policy ruling command ID was already used for a different action.")
		}
		return prior.receipt, nil
	}
	if !errors.Is(priorErr, sql.ErrNoRows) {
		return zero, priorErr
	}
	if err = validatePolicyRulingCommand(command); err != nil {
		return zero, err
	}
	var principal string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return zero, err
	}
	if principal == "" || principal != string(command.Endpoint.PrincipalID) {
		return zero, catalogError(seam.CodeAttachmentStale, "policy_ruling_principal_mismatch", "The policy park principal no longer matches this conversation catalog.")
	}
	if err = requireEndpointTx(ctx, tx, command.Endpoint); err != nil {
		return zero, err
	}
	park, view, owner, err := readQualifiedRulingPark(ctx, tx, command.ParkID, command.Endpoint.PrincipalID)
	if err != nil {
		return zero, err
	}
	if command.Action == seam.PolicyParkRaise {
		if err = validatePolicyRulingRaise(command.Raise, view); err != nil {
			return zero, err
		}
	}
	priorID, priorState, priorPrincipal, err := activePolicyRuling(ctx, tx, command.ParkID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}
	hasPrior := err == nil
	if hasPrior {
		if priorPrincipal != principal {
			return zero, policyParkMalformed("policy_ruling_principal_source_mismatch", nil)
		}
		priorRecord, readErr := readPolicyRulingTx(ctx, tx, command.Endpoint.PrincipalID, priorID)
		if readErr != nil || priorRecord.receipt.ParkID != command.ParkID || priorRecord.receipt.State != priorState {
			if readErr != nil {
				return zero, readErr
			}
			return zero, policyParkMalformed("policy_ruling_active_source_mismatch", nil)
		}
	}
	if hasPrior && (priorState == "cancel_requested" || command.Action != seam.PolicyParkCancel) {
		return zero, catalogError(seam.CodeConversationBusy, "policy_ruling_already_active", "Another policy park ruling is still pending.")
	}
	if park.State == "resuming" && command.Action != seam.PolicyParkCancel {
		return zero, catalogError(seam.CodeConversationBusy, "policy_park_resuming", "The pending conversation is already resuming.")
	}
	if command.Action != seam.PolicyParkCancel && park.State != "parked" {
		return zero, journalError(seam.CodeConversationActionConflict, "policy_park_not_parked", "This policy park can no longer accept that ruling.")
	}
	if command.Action == seam.PolicyParkCancel && park.State == "cancel_requested" {
		return zero, catalogError(seam.CodeConversationBusy, "policy_park_cancel_pending", "Cancellation is already pending for this policy park.")
	}
	if hasPrior {
		if priorState != "pending" && priorState != "ready" && priorState != "resuming" {
			return zero, policyParkMalformed("policy_ruling_active_state_invalid", nil)
		}
		if _, err = tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state='superseded',cause='cancel_requested',updated_at=? WHERE command_id=? AND state=?`,
			rfc3339Now(), string(priorID), priorState); err != nil {
			return zero, err
		}
	}
	now := time.Now().UTC()
	state := "pending"
	var configCommandID any
	if command.Action == seam.PolicyParkSendOnce {
		state, park.State = "ready", "ready"
	} else if command.Action == seam.PolicyParkCancel {
		state, park.State = "cancel_requested", "cancel_requested"
	}
	if command.Action == seam.PolicyParkRaise {
		configCommandID = seam.NewOpaqueID()
	}
	if command.Action != seam.PolicyParkRaise {
		result, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_parks SET state=?,revision=revision+1,updated_at=? WHERE park_id=? AND state=?`,
			park.State, now.Format(time.RFC3339Nano), string(command.ParkID), park.PriorState)
		if updateErr != nil {
			return zero, updateErr
		}
		count, countErr := result.RowsAffected()
		if countErr != nil {
			return zero, countErr
		}
		if count != 1 {
			return zero, catalogError(seam.CodeConversationActionConflict, "policy_park_changed", "The policy park changed before this ruling was recorded.")
		}
	}
	ownerRaw, err := json.Marshal(owner)
	if err != nil {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_ruling_owner_invalid", "The policy park owner is invalid.")
	}
	ruling := seam.PolicyParkRulingReceipt{CommandID: command.CommandID, ParkID: command.ParkID, OperationID: park.OperationID,
		Action: command.Action, State: state, CreatedAt: now, UpdatedAt: now}
	if id, ok := configCommandID.(seam.OpaqueID); ok {
		ruling.ConfigCommandID = id
	}
	if _, err = tx.Exec(ctx, `INSERT INTO conversation_policy_rulings(command_id,principal_id,park_id,operation_id,action,request_digest,command_json,owner_json,state,config_command_id,cause,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?, '',?,?)`, string(command.CommandID), principal, string(command.ParkID), string(park.OperationID), string(command.Action), digest,
		string(commandRaw), string(ownerRaw), state, configCommandID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	s.log.Info("conversation.policy_park.ruling_recorded", "module", "conversation", "receipt", true,
		"command_id", ruling.CommandID, "park_id", ruling.ParkID, "operation_id", ruling.OperationID,
		"action", ruling.Action, "state", ruling.State, "config_command_id", ruling.ConfigCommandID)
	return ruling, nil
}

type policyRulingPark struct {
	OperationID seam.OpaqueID
	State       string
	PriorState  string
}

func readQualifiedRulingPark(ctx context.Context, tx policyRulingQueryer, parkID, principal seam.OpaqueID) (policyRulingPark, seam.UsageAttemptView, policyParkOwner, error) {
	var park policyRulingPark
	var savedPrincipal, attemptID, projection, ownerRaw string
	var revision int64
	err := tx.QueryRow(ctx, `SELECT p.principal_id,p.operation_id,p.attempt_id,p.state,p.revision,p.owner_json,u.projection_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id WHERE p.park_id=?`, string(parkID)).
		Scan(&savedPrincipal, &park.OperationID, &attemptID, &park.State, &revision, &ownerRaw, &projection)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return park, seam.UsageAttemptView{}, policyParkOwner{}, catalogError(seam.CodeConversationMissing, "policy_park_missing", "The pending policy park is no longer available.")
		}
		return park, seam.UsageAttemptView{}, policyParkOwner{}, err
	}
	if savedPrincipal != string(principal) || attemptID != string(parkID) || revision < 1 || !policyParkIsActive(park.State) {
		return park, seam.UsageAttemptView{}, policyParkOwner{}, catalogError(seam.CodeConversationActionConflict, "policy_park_inactive", "This policy park is no longer active.")
	}
	qualified, err := qualifyPolicyParkTx(ctx, tx, park.OperationID, parkID)
	if err != nil {
		return park, seam.UsageAttemptView{}, policyParkOwner{}, err
	}
	if !qualified {
		return park, seam.UsageAttemptView{}, policyParkOwner{}, policyParkMalformed("policy_park_source_unqualified", nil)
	}
	var view seam.UsageAttemptView
	var owner policyParkOwner
	if json.Unmarshal([]byte(projection), &view) != nil || json.Unmarshal([]byte(ownerRaw), &owner) != nil || owner.PrincipalID != principal {
		return park, seam.UsageAttemptView{}, policyParkOwner{}, policyParkMalformed("policy_park_source_invalid", nil)
	}
	park.PriorState = park.State
	return park, view, owner, nil
}

func activePolicyRuling(ctx context.Context, tx *ledger.WriteTx, parkID seam.OpaqueID) (seam.OpaqueID, string, string, error) {
	var id seam.OpaqueID
	var state, principal string
	err := tx.QueryRow(ctx, `SELECT command_id,state,principal_id FROM conversation_policy_rulings WHERE park_id=? AND state IN ('pending','ready','resuming','cancel_requested')`, string(parkID)).Scan(&id, &state, &principal)
	return id, state, principal, err
}

func rfc3339Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
