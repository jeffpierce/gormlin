package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyParkClaimSnapshot struct {
	continuation      seam.PolicyParkContinuation
	parkState         string
	parkRevision      int64
	owner             policyParkOwner
	priorClaimID      seam.OpaqueID
	priorEndpoint     seam.SurfaceEndpoint
	priorEndpointRaw  string
	priorRevision     int64
	priorProcess      seam.HostProcessIdentity
	priorProcessKnown bool
	currentProcess    seam.HostProcessIdentity
	checkpointRaw     string
	commandRaw        string
	accepted          seam.Accepted
}

func validPolicyExecutorEndpoint(e seam.SurfaceEndpoint) bool {
	return e.EndpointID != "" && e.Generation > 0 && e.HostID != "" && e.PrincipalID != ""
}

func readPolicyParkClaimSnapshot(ctx context.Context, q policyRulingQueryer, operationID, parkID seam.OpaqueID, current seam.SurfaceEndpoint) (policyParkClaimSnapshot, error) {
	var out policyParkClaimSnapshot
	if !validPolicyExecutorEndpoint(current) {
		return out, catalogError(seam.CodeAttachmentStale, "policy_park_claim_endpoint_invalid", "The current conversation executor endpoint is invalid.")
	}
	if err := requirePolicyRulingPrincipal(ctx, q, current.PrincipalID); err != nil {
		return out, err
	}
	if err := requireEndpointTx(ctx, q, current); err != nil {
		return out, err
	}
	currentProcess, currentKnown, err := endpointProcessTx(ctx, q, current)
	if err != nil {
		return out, err
	}
	if !currentKnown {
		return out, orphanHeld("policy_park_current_process_missing", "The current executor process identity is not registered; the policy park remains held.")
	}
	var principal, operation, attempt, state, reason, checkpointRaw, ownerRaw, usageRaw string
	if err = q.QueryRow(ctx, `SELECT p.principal_id,p.operation_id,p.attempt_id,p.state,p.reason,p.revision,p.checkpoint_json,p.owner_json,u.projection_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id WHERE p.park_id=?`, string(parkID)).
		Scan(&principal, &operation, &attempt, &state, &reason, &out.parkRevision, &checkpointRaw, &ownerRaw, &usageRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, policyParkMalformed("claim_park_source_missing", err)
		}
		return out, err
	}
	if principal != string(current.PrincipalID) || operation != string(operationID) || attempt != string(parkID) || out.parkRevision < 1 {
		return out, policyParkMalformed("claim_park_identity_invalid", nil)
	}
	if state != "parked" && state != "ready" && state != "resuming" && state != "cancel_requested" {
		return out, catalogError(seam.CodeConversationActionConflict, "policy_park_not_claimable", "This policy park is no longer active.")
	}
	owner, sourceOperation, view, err := verifyHistoricalPolicyPark(ctx, q, parkID, current.PrincipalID)
	if err != nil {
		return out, err
	}
	if sourceOperation != operationID || view.Reason != reason || view.Attribution.AttemptID != parkID || view.Attribution.OperationID != operationID {
		return out, policyParkMalformed("claim_park_source_mismatch", nil)
	}
	qualified, err := qualifyPolicyParkTx(ctx, q, operationID, parkID)
	if err != nil {
		return out, err
	}
	if !qualified {
		return out, policyParkMalformed("claim_park_dispatch_inactive", nil)
	}
	var checkpoint seam.PolicyParkCheckpoint
	if json.Unmarshal([]byte(checkpointRaw), &checkpoint) != nil || validatePolicyParkCheckpoint(checkpoint, view) != nil {
		return out, policyParkMalformed("claim_checkpoint_invalid", nil)
	}
	accepted, origin, err := readAcceptedDispatch(ctx, q, operationID)
	if err != nil {
		return out, err
	}
	if origin.Endpoint != owner.Endpoint || origin.Endpoint.PrincipalID != current.PrincipalID {
		return out, policyParkMalformed("claim_original_endpoint_mismatch", nil)
	}
	var commandRaw string
	if err = q.QueryRow(ctx, `SELECT command_json FROM dispatch_intents WHERE operation_id=?`, string(operationID)).Scan(&commandRaw); err != nil {
		return out, err
	}
	var command seam.SendCommand
	if len(commandRaw) == 0 || len(commandRaw) > maxJournalPayload || json.Unmarshal([]byte(commandRaw), &command) != nil ||
		!validPolicyParkClaimCommand(command, view, accepted, owner) {
		return out, policyParkMalformed("claim_original_command_invalid", nil)
	}
	command.Origin = &origin
	var claimID, endpointRaw string
	var revision int64
	err = q.QueryRow(ctx, `SELECT claim_id,endpoint_json,revision FROM conversation_policy_claims WHERE operation_id=?`, string(operationID)).
		Scan(&claimID, &endpointRaw, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		out.priorEndpoint = origin.Endpoint
	} else if err != nil {
		return out, err
	} else {
		if claimID == "" || revision < 1 || json.Unmarshal([]byte(endpointRaw), &out.priorEndpoint) != nil || !validPolicyExecutorEndpoint(out.priorEndpoint) ||
			out.priorEndpoint.PrincipalID != current.PrincipalID {
			return out, policyParkMalformed("claim_prior_row_invalid", nil)
		}
		out.priorClaimID, out.priorRevision, out.priorEndpointRaw = seam.OpaqueID(claimID), revision, endpointRaw
	}
	if _, err = endpointStateTx(ctx, q, out.priorEndpoint); err != nil {
		return out, err
	}
	out.priorProcess, out.priorProcessKnown, err = endpointProcessTx(ctx, q, out.priorEndpoint)
	if err != nil {
		return out, err
	}
	out.continuation = seam.PolicyParkContinuation{ParkID: parkID, ClaimID: out.priorClaimID,
		ClaimEndpoint: current, Checkpoint: checkpoint, Command: command, Accepted: accepted}
	out.parkState, out.owner, out.currentProcess = state, owner, currentProcess
	out.checkpointRaw, out.commandRaw, out.accepted = checkpointRaw, commandRaw, accepted
	return out, nil
}

func validPolicyParkClaimCommand(command seam.SendCommand, view seam.UsageAttemptView, accepted seam.Accepted, owner policyParkOwner) bool {
	a := view.Attribution
	if !sameJSON(command.ConfigRevision, accepted.ConfigRevision) || command.ExecutionMode != accepted.SelectedBinding.ExecutionMode ||
		accepted.Input == nil || !sameJSON(command.Input, *accepted.Input) ||
		(command.Causal.CommandID != "" && command.Causal.CommandID != a.CommandID) {
		return false
	}
	if accepted.SelectedRouteModel != nil {
		if command.RouteModel == nil || command.ModelBindingID != "" || !seam.SameRouteModelSelection(*command.RouteModel, accepted.SelectedRouteModel.RouteModelIntent) {
			return false
		}
	} else if command.RouteModel != nil || command.ModelBindingID != accepted.SelectedBinding.ModelBindingID {
		return false
	}
	return command.SchemaVersion == seam.SchemaSendCommand && command.OperationID == a.OperationID && command.TraceID == a.TraceID &&
		command.CommandID == a.CommandID && command.StandingAgentID == a.StandingAgentID &&
		command.ConversationID == a.ConversationID && command.ConversationHeadID == a.HeadID && command.ExpectedConversationGeneration == a.Generation &&
		command.MessageID == a.MessageID && command.MessageGeneration == a.MessageGeneration &&
		accepted.OperationID == a.OperationID && accepted.CommandID == command.CommandID && accepted.TraceID == a.TraceID &&
		accepted.ConversationID == command.ConversationID && accepted.ConversationHeadID == command.ConversationHeadID &&
		accepted.ExpectedConversationGeneration == command.ExpectedConversationGeneration && accepted.MessageID == command.MessageID &&
		accepted.MessageGeneration == command.MessageGeneration && accepted.StandingAgentID == command.StandingAgentID &&
		owner.OperationID == a.OperationID && owner.CommandID == a.CommandID && owner.TraceID == a.TraceID &&
		owner.ConversationID == a.ConversationID && owner.HeadID == a.HeadID && owner.Generation == a.Generation &&
		owner.MessageID == a.MessageID && owner.MessageGeneration == a.MessageGeneration && owner.StandingAgentID == a.StandingAgentID
}

func policyClaimSameExecutor(snapshot policyParkClaimSnapshot) bool {
	return snapshot.priorEndpoint == snapshot.continuation.ClaimEndpoint && snapshot.priorProcessKnown &&
		snapshot.priorProcess == snapshot.currentProcess
}

func samePolicyParkClaimSource(a, b policyParkClaimSnapshot) bool {
	return a.parkState == b.parkState && a.parkRevision == b.parkRevision && sameJSON(a.owner, b.owner) &&
		a.priorClaimID == b.priorClaimID && a.priorEndpoint == b.priorEndpoint && a.priorEndpointRaw == b.priorEndpointRaw &&
		a.priorRevision == b.priorRevision && a.priorProcess == b.priorProcess && a.priorProcessKnown == b.priorProcessKnown &&
		a.currentProcess == b.currentProcess && a.checkpointRaw == b.checkpointRaw && a.commandRaw == b.commandRaw &&
		sameJSON(a.accepted, b.accepted) && sameJSON(a.continuation.Checkpoint, b.continuation.Checkpoint)
}

func marshalPolicyClaimEndpoint(endpoint seam.SurfaceEndpoint) (string, error) {
	raw, err := json.Marshal(endpoint)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func requireOnePolicyClaimUpdate(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return journalError(seam.CodeConversationActionConflict, "policy_park_claim_changed", "Another executor changed this policy park claim.")
	}
	return nil
}
