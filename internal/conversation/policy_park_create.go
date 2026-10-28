package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CreatePolicyParkTx registers the message-owned continuation of a held turn in
// process. The transaction argument is unused: holds are never persisted.
func (s *Store) CreatePolicyParkTx(_ context.Context, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return s.createPolicyParkLocked(view, preparation)
}

func (s *Store) createPolicyParkLocked(view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
	if s == nil {
		return journalError(seam.CodeProtocolUnqualified, "park_store_missing", "The policy park store is unavailable.")
	}
	if s.currentEndpoint == nil {
		return catalogError(seam.CodeAttachmentStale, "park_endpoint_missing", "The pending conversation endpoint is no longer current.")
	}
	a := view.Attribution
	owner := policyParkOwner{PrincipalID: s.currentEndpoint.PrincipalID, Endpoint: *s.currentEndpoint, OperationID: a.OperationID,
		CommandID: a.CommandID, TraceID: a.TraceID, ConversationID: a.ConversationID, HeadID: a.HeadID, Generation: a.Generation,
		StandingAgentID: a.StandingAgentID, MessageID: a.MessageID, MessageGeneration: a.MessageGeneration,
		ConfigRevision: a.ConfigRevision, SelectedBinding: a.SelectedBinding, SelectedRouteModel: a.SelectedRouteModel}
	parkID := a.AttemptID
	if _, ok := policyHolds.holds[parkID]; ok {
		return nil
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

func sameJSON(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}
