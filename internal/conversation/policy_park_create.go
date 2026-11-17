package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CreatePolicyPark registers the message-owned continuation of a held turn in
// process and records the hold on its conversation.
func (s *Store) CreatePolicyPark(_ context.Context, view seam.UsageAttemptView, preparation seam.PolicyParkPreparation) error {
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
	opened := policyHoldOpened{Reason: view.Reason, Created: a.AdmittedAt.UTC(), Owner: owner, Usage: view}
	if preparation.Checkpoint.BeforeProviderRequest {
		cp := preparation.Checkpoint
		opened.Checkpoint = &cp
	} else {
		opened.StopCause = holdStopAfterProviderStep
	}
	if err := s.writePolicyHoldFact(a.ConversationID, policyHoldFact{Kind: holdFactOpened, ParkID: parkID,
		OperationID: a.OperationID, Opened: &opened}); err != nil {
		s.log.Error("conversation.policy_hold.fact_write_failed", "module", "conversation", "fact", holdFactOpened,
			"park_id", parkID, "operation_id", a.OperationID, "conversation_id", a.ConversationID, "cause", err.Error())
		return journalError(seam.CodeProtocolUnqualified, "policy_hold_not_durable", "The policy hold could not be recorded on its conversation.")
	}
	policyHolds.holds[parkID] = &policyHold{id: parkID, principal: owner.PrincipalID, conversation: a.ConversationID, operation: a.OperationID,
		state: "parked", reason: view.Reason, revision: 1, created: a.AdmittedAt.UTC(), updated: a.AdmittedAt.UTC(),
		checkpoint: preparation.Checkpoint, owner: owner, usage: view, store: s}
	policyParkChanged()
	s.log.Info("conversation.policy_park.created", "module", "conversation", "park_id", parkID, "operation_id", a.OperationID,
		"conversation_id", a.ConversationID, "reason", view.Reason, "phase", preparation.Checkpoint.Phase,
		"before_provider_request", preparation.Checkpoint.BeforeProviderRequest, "durable", true)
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
	policyParkChanged()
	return nil
}

func sameJSON(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}
