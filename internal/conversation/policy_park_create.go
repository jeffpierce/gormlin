package conversation

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CreatePolicyParkTx registers the message-owned continuation of a held turn in
// process. The transaction argument is unused: holds are never persisted.
func (s *Store) CreatePolicyParkTx(_ context.Context, _ *ledger.WriteTx, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return s.createPolicyParkLocked(view, preparation)
}

func (s *Store) createPolicyParkLocked(view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	if s == nil {
		return journalError(seam.CodeProtocolUnqualified, "park_store_missing", "The policy park store is unavailable.")
	}
	if err := validatePolicyParkCheckpoint(preparation.Checkpoint, view); err != nil {
		return err
	}
	if err := qualifyPolicyParkBoundary(view, view.Attribution.AttemptID); err != nil {
		return err
	}
	if err := qualifyRetainedRequestDecision(view); err != nil {
		return err
	}
	if s.currentEndpoint == nil || s.currentEndpoint.EndpointID == "" || s.currentEndpoint.PrincipalID == "" {
		return catalogError(seam.CodeAttachmentStale, "park_endpoint_missing", "The pending conversation endpoint is no longer current.")
	}
	a := view.Attribution
	owner := policyParkOwner{PrincipalID: s.currentEndpoint.PrincipalID, Endpoint: *s.currentEndpoint, OperationID: a.OperationID,
		CommandID: a.CommandID, TraceID: a.TraceID, ConversationID: a.ConversationID, HeadID: a.HeadID, Generation: a.Generation,
		StandingAgentID: a.StandingAgentID, MessageID: a.MessageID, MessageGeneration: a.MessageGeneration,
		ConfigRevision: a.ConfigRevision, SelectedBinding: a.SelectedBinding, SelectedRouteModel: a.SelectedRouteModel}
	parkID := a.AttemptID
	if prior, ok := policyHolds.holds[parkID]; ok {
		if prior.operation == a.OperationID && prior.conversation == a.ConversationID && prior.reason == view.Reason &&
			sameJSON(prior.checkpoint, preparation.Checkpoint) {
			return nil
		}
		return journalError(seam.CodeConversationActionConflict, "park_identity_reused", "This policy hold identity is already retained with different state.")
	}
	if preparation.ExistingOnly {
		return journalError(seam.CodeProtocolUnqualified, "park_replay_missing", "The original policy hold has no retained park.")
	}
	if policyHolds.activeForOperation(a.OperationID) != nil {
		return journalError(seam.CodeConversationBusy, "operation_already_parked", "This accepted operation already has a pending policy hold.")
	}
	policyHolds.holds[parkID] = &policyHold{id: parkID, principal: owner.PrincipalID, conversation: a.ConversationID, operation: a.OperationID,
		state: "parked", reason: view.Reason, revision: 1, created: a.AdmittedAt.UTC(), updated: a.AdmittedAt.UTC(),
		checkpoint: preparation.Checkpoint, owner: owner, usage: view}
	s.log.Info("conversation.policy_park.created", "module", "conversation", "park_id", parkID, "operation_id", a.OperationID,
		"conversation_id", a.ConversationID, "reason", view.Reason, "phase", preparation.Checkpoint.Phase)
	return nil
}

// AttachPolicyParkSource gives a hold the original command and acceptance its
// continuation returns to the executor. The message host calls it once, when
// it parks the turn.
func (s *Store) AttachPolicyParkSource(parkID seam.OpaqueID, command seam.SendCommand, accepted seam.Accepted) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	h := policyHolds.holds[parkID]
	if h == nil || !policyParkIsActive(h.state) || h.operation != accepted.OperationID {
		return catalogError(seam.CodeConversationMissing, "policy_park_missing", "The pending policy park is no longer available.")
	}
	h.command, h.accepted = &command, &accepted
	return nil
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
