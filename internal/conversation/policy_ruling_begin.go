package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BeginPolicyParkRuling records the operator's ruling on a held turn in
// process. send_once and cancel take effect at once; raise stays pending until
// its configuration edit is observed by CompletePolicyParkRaise.
func (s *Store) BeginPolicyParkRuling(_ context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	var zero seam.PolicyParkRulingReceipt
	if s == nil || !s.policyParksEnabled {
		return zero, journalError(seam.CodePolicyUnavailable, "policy_park_ruling_unavailable", "Policy park rulings are unavailable.")
	}
	if command.CommandID == "" || command.ParkID == "" || command.Endpoint.PrincipalID == "" {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_park_ruling_identity", "The policy park ruling is invalid.")
	}
	principal := command.Endpoint.PrincipalID
	digest, _, err := policyRulingCommandDigest(principal, command)
	if err != nil {
		return zero, err
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if prior := policyHolds.rulings[command.CommandID]; prior != nil && prior.owner.PrincipalID == principal {
		if prior.digest != digest || prior.command.ParkID != command.ParkID || prior.command.Action != command.Action {
			return zero, journalError(seam.CodeConversationActionConflict, "policy_ruling_command_reused", "This policy ruling command ID was already used for a different action.")
		}
		return prior.receipt, nil
	}
	if err = validatePolicyRulingCommand(command); err != nil {
		return zero, err
	}
	if s.currentEndpoint == nil || s.currentEndpoint.PrincipalID != principal {
		return zero, catalogError(seam.CodeAttachmentStale, "policy_ruling_principal_mismatch", "The policy park principal no longer matches this conversation.")
	}
	hold := policyHolds.holds[command.ParkID]
	if hold == nil {
		return zero, catalogError(seam.CodeConversationMissing, "policy_park_missing", "The pending policy park is no longer available.")
	}
	if hold.principal != principal || !policyParkIsActive(hold.state) {
		return zero, catalogError(seam.CodeConversationActionConflict, "policy_park_inactive", "This policy park is no longer active.")
	}
	if command.Action == seam.PolicyParkRaise {
		if err = validatePolicyRulingRaise(command.Raise, hold.usage); err != nil {
			return zero, err
		}
	}
	prior := policyHolds.activeRuling(command.ParkID)
	if prior != nil && (prior.receipt.State == "cancel_requested" || command.Action != seam.PolicyParkCancel) {
		return zero, catalogError(seam.CodeConversationBusy, "policy_ruling_already_active", "Another policy park ruling is still pending.")
	}
	if hold.state == "resuming" && command.Action != seam.PolicyParkCancel {
		return zero, catalogError(seam.CodeConversationBusy, "policy_park_resuming", "The pending conversation is already resuming.")
	}
	if command.Action != seam.PolicyParkCancel && hold.state != "parked" {
		return zero, journalError(seam.CodeConversationActionConflict, "policy_park_not_parked", "This policy park can no longer accept that ruling.")
	}
	if command.Action == seam.PolicyParkCancel && hold.state == "cancel_requested" {
		return zero, catalogError(seam.CodeConversationBusy, "policy_park_cancel_pending", "Cancellation is already pending for this policy park.")
	}
	if prior != nil {
		prior.touch("superseded", "cancel_requested")
	}
	now := time.Now().UTC()
	ruling := &policyRuling{command: command, owner: hold.owner, digest: digest, receipt: seam.PolicyParkRulingReceipt{
		CommandID: command.CommandID, ParkID: command.ParkID, OperationID: hold.operation, Action: command.Action,
		State: "pending", CreatedAt: now, UpdatedAt: now}}
	switch command.Action {
	case seam.PolicyParkSendOnce:
		ruling.receipt.State = "ready"
		hold.touch("ready")
	case seam.PolicyParkCancel:
		ruling.receipt.State = "cancel_requested"
		hold.touch("cancel_requested")
	case seam.PolicyParkRaise:
		ruling.receipt.ConfigCommandID = seam.NewOpaqueID()
	}
	policyHolds.rulings[command.CommandID] = ruling
	s.log.Info("conversation.policy_park.ruling_recorded", "module", "conversation", "command_id", command.CommandID,
		"park_id", command.ParkID, "operation_id", hold.operation, "action", command.Action, "state", ruling.receipt.State,
		"park_state", hold.state, "superseded_prior", prior != nil, "config_command_id", ruling.receipt.ConfigCommandID)
	return ruling.receipt, nil
}
