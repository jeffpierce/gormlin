package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadPolicyParkSignal is the live message-host port. It deliberately reads no
// checkpoint and cannot claim or refresh a parked operation for another owner.
func (s *Store) ReadPolicyParkSignal(ctx context.Context, operationID, parkID seam.OpaqueID) (seam.PolicyParkSignal, error) {
	var out seam.PolicyParkSignal
	if s == nil || s.ledger == nil || !s.policyParksEnabled || operationID == "" || parkID == "" ||
		s.currentEndpoint == nil || s.currentEndpoint.EndpointID == "" || s.currentEndpoint.Generation <= 0 ||
		s.currentEndpoint.PrincipalID == "" {
		return out, journalError(seam.CodeProtocolUnqualified, "policy_park_signal_identity", "A migrated policy park and current conversation endpoint are required.")
	}
	endpoint := *s.currentEndpoint
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = requirePolicyRulingPrincipal(ctx, tx, endpoint.PrincipalID); err != nil {
		return out, err
	}
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	var storedPark, storedOperation, principal, attempt, state, ownerRaw string
	err = tx.QueryRow(ctx, `SELECT park_id,operation_id,principal_id,attempt_id,state,owner_json
		FROM conversation_policy_parks WHERE park_id=?`, string(parkID)).Scan(
		&storedPark, &storedOperation, &principal, &attempt, &state, &ownerRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, policyParkMalformed("policy_park_signal_source_missing", err)
	}
	if err != nil {
		return out, err
	}
	if storedPark != string(parkID) || storedOperation != string(operationID) || principal != string(endpoint.PrincipalID) ||
		attempt != string(parkID) || !validPolicyParkState(state) || len(ownerRaw) == 0 || len(ownerRaw) > maxJournalPayload {
		return out, policyParkMalformed("policy_park_signal_source_invalid", nil)
	}
	var storedOwner policyParkOwner
	if json.Unmarshal([]byte(ownerRaw), &storedOwner) != nil {
		return out, policyParkMalformed("policy_park_signal_owner_invalid", nil)
	}
	var owner policyParkOwner
	if policyParkIsActive(state) {
		qualified, qualifyErr := qualifyPolicyParkTx(ctx, tx, operationID, parkID)
		if qualifyErr != nil {
			return out, qualifyErr
		}
		if !qualified {
			return out, policyParkMalformed("policy_park_signal_active_source_unqualified", nil)
		}
		owner = storedOwner
	} else {
		var sourceOperation seam.OpaqueID
		owner, sourceOperation, _, err = verifyHistoricalPolicyPark(ctx, tx, parkID, endpoint.PrincipalID)
		if err != nil {
			return out, err
		}
		if sourceOperation != operationID {
			return out, policyParkMalformed("policy_park_signal_historical_operation_mismatch", nil)
		}
	}
	if owner.PrincipalID != endpoint.PrincipalID || owner.OperationID != operationID || !sameJSON(owner, storedOwner) {
		return out, policyParkMalformed("policy_park_signal_owner_source_mismatch", nil)
	}
	if err = requirePolicyExecutionEndpointTx(ctx, tx, operationID, owner.Endpoint, endpoint); err != nil {
		return out, err
	}
	out = seam.PolicyParkSignal{ParkID: parkID, OperationID: operationID, State: state}
	if policyParkIsActive(state) {
		out.Resume, err = policyParkSignalResume(ctx, tx, endpoint.PrincipalID, operationID, parkID, state)
		if err != nil {
			return seam.PolicyParkSignal{}, err
		}
	}
	return out, nil
}

func policyParkSignalResume(ctx context.Context, q policyRulingQueryer, principal, operationID, parkID seam.OpaqueID, parkState string) (*seam.PolicyParkResume, error) {
	var commandID seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT command_id FROM conversation_policy_rulings WHERE park_id=?
		AND state IN ('pending','ready','resuming','cancel_requested')`, string(parkID)).Scan(&commandID)
	if errors.Is(err, sql.ErrNoRows) {
		if parkState == "parked" {
			return nil, nil
		}
		return nil, policyParkMalformed("policy_park_signal_active_ruling_missing", err)
	}
	if err != nil {
		return nil, err
	}
	ruling, err := readPolicyRulingTx(ctx, q, principal, commandID)
	if err != nil {
		return nil, err
	}
	receipt := ruling.receipt
	if receipt.ParkID != parkID || receipt.OperationID != operationID || receipt.CommandID != commandID {
		return nil, policyParkMalformed("policy_park_signal_ruling_identity_mismatch", nil)
	}
	resumableAction := receipt.Action == seam.PolicyParkSendOnce || receipt.Action == seam.PolicyParkRaise
	switch parkState {
	case "parked":
		if receipt.Action == seam.PolicyParkRaise && receipt.State == "pending" && receipt.AuthorizedAttemptID == "" {
			return nil, nil
		}
		return nil, policyParkMalformed("policy_park_signal_parked_ruling_state", nil)
	case "ready":
		if resumableAction && receipt.State == "ready" && receipt.AuthorizedAttemptID == "" {
			return &seam.PolicyParkResume{ParkID: parkID, RulingCommandID: commandID}, nil
		}
		return nil, policyParkMalformed("policy_park_signal_ready_ruling_invalid", nil)
	case "resuming":
		if resumableAction && receipt.State == "resuming" && receipt.AuthorizedAttemptID != "" {
			return nil, nil
		}
		return nil, policyParkMalformed("policy_park_signal_resuming_ruling_invalid", nil)
	case "cancel_requested":
		if receipt.Action == seam.PolicyParkCancel && receipt.State == "cancel_requested" && receipt.AuthorizedAttemptID == "" {
			return nil, nil
		}
		return nil, policyParkMalformed("policy_park_signal_cancel_ruling_invalid", nil)
	default:
		return nil, policyParkMalformed("policy_park_signal_active_state_invalid", nil)
	}
}

var _ seam.PolicyParkSignalReader = (*Store)(nil)
