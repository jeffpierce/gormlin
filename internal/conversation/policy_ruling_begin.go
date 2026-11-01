package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BeginPolicyParkRuling records the operator's ruling on a held turn in
// process. send_once and cancel take effect at once; raise stays pending until
// CompletePolicyParkRaise records the result of its settings edit.
func (s *Store) BeginPolicyParkRuling(_ context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	var zero seam.PolicyParkRulingReceipt
	if s == nil || !s.policyParksEnabled {
		return zero, journalError(seam.CodePolicyUnavailable, "policy_park_ruling_unavailable", "Policy park rulings are unavailable.")
	}
	if command.CommandID == "" || command.ParkID == "" {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_park_ruling_identity", "The policy park ruling is invalid.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if err := validatePolicyRulingCommand(command); err != nil {
		return zero, err
	}
	hold := policyHolds.holds[command.ParkID]
	if hold == nil {
		return zero, catalogError(seam.CodeConversationMissing, "policy_park_missing", "The pending policy park is no longer available.")
	}
	if !policyParkIsActive(hold.state) {
		return zero, catalogError(seam.CodeConversationActionConflict, "policy_park_inactive", "This policy park is no longer active.")
	}
	if command.Action == seam.PolicyParkRaise {
		if err := validatePolicyRulingRaise(command.Raise, hold.usage); err != nil {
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
	now := time.Now().UTC()
	ruling := &policyRuling{command: command, owner: hold.owner, store: s, receipt: seam.PolicyParkRulingReceipt{
		CommandID: command.CommandID, ParkID: command.ParkID, OperationID: hold.operation, Action: command.Action,
		State: "pending", CreatedAt: now, UpdatedAt: now}}
	switch command.Action {
	case seam.PolicyParkSendOnce:
		ruling.receipt.State = "ready"
	case seam.PolicyParkCancel:
		ruling.receipt.State = "cancel_requested"
	case seam.PolicyParkRaise:
		ruling.receipt.ConfigCommandID = seam.NewOpaqueID()
	}
	// The ruling is durable before it changes anything a worker can observe.
	if err := ruling.persist(); err != nil {
		s.log.Error("conversation.policy_hold.fact_write_failed", "module", "conversation", "fact", holdFactRuling,
			"park_id", command.ParkID, "command_id", command.CommandID, "operation_id", hold.operation,
			"conversation_id", hold.conversation, "cause", err.Error())
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_ruling_not_durable", "The policy park ruling could not be recorded on its conversation.")
	}
	if prior != nil {
		prior.touch("superseded", "cancel_requested")
	}
	switch command.Action {
	case seam.PolicyParkSendOnce:
		hold.touch("ready")
	case seam.PolicyParkCancel:
		hold.touch("cancel_requested")
	}
	policyHolds.rulings[command.CommandID] = ruling
	s.log.Info("conversation.policy_park.ruling_recorded", "module", "conversation", "command_id", command.CommandID,
		"park_id", command.ParkID, "operation_id", hold.operation, "action", command.Action, "state", ruling.receipt.State,
		"park_state", hold.state, "superseded_prior", prior != nil, "config_command_id", ruling.receipt.ConfigCommandID)
	return ruling.receipt, nil
}
