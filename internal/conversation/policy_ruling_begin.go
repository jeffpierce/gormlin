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
	if same := samePolicyRuling(command, prior, hold); same != nil {
		// The ruling the operator asked for is already recorded (a repeat, or a
		// cancel while a cancel is pending): answer with it.
		s.log.Info("conversation.policy_park.ruling_applied", "module", "conversation", "command_id", command.CommandID,
			"park_id", command.ParkID, "operation_id", hold.operation, "action", command.Action, "park_state", hold.state,
			"recorded_command_id", same.command.CommandID, "decision", "already_recorded", "cause", "same_ruling_pending")
		return same.receipt, nil
	}
	// A different ruling still pending owns the held turn's resume: replacing it
	// would let its settings edit or claim resume the turn under a ruling that no
	// longer exists, so the resume would be refused as missing its grant.
	if prior != nil && (prior.receipt.State == "cancel_requested" || command.Action != seam.PolicyParkCancel) {
		return zero, catalogError(seam.CodeConversationBusy, "policy_ruling_already_active", "Another policy park ruling is still pending.")
	}
	// The turn already continues under an earlier ruling; a send-once or raise
	// has no held request left to apply to.
	if hold.state == "resuming" && command.Action != seam.PolicyParkCancel {
		return zero, catalogError(seam.CodeConversationBusy, "policy_park_resuming", "The pending conversation is already resuming.")
	}
	if command.Action != seam.PolicyParkCancel && hold.state != "parked" {
		return zero, journalError(seam.CodeConversationActionConflict, "policy_park_not_parked", "This policy park can no longer accept that ruling.")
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
	policyHolds.rulingSeq++
	ruling.seq = policyHolds.rulingSeq
	policyHolds.rulings[command.CommandID] = ruling
	s.log.Info("conversation.policy_park.ruling_recorded", "module", "conversation", "command_id", command.CommandID,
		"park_id", command.ParkID, "operation_id", hold.operation, "action", command.Action, "state", ruling.receipt.State,
		"park_state", hold.state, "superseded_prior", prior != nil, "config_command_id", ruling.receipt.ConfigCommandID)
	return ruling.receipt, nil
}

// samePolicyRuling returns the recorded ruling that already does what command
// asks: the unresolved ruling of the same action (a raise must ask for the same
// limits), or the cancel last recorded for the hold (by sequence, not clock).
// Caller holds policyHolds.mu.
func samePolicyRuling(command seam.PolicyParkRulingCommand, prior *policyRuling, hold *policyHold) *policyRuling {
	if prior != nil && prior.command.Action == command.Action &&
		(command.Action != seam.PolicyParkRaise || sameJSON(prior.command.Raise, command.Raise)) {
		return prior
	}
	if command.Action != seam.PolicyParkCancel || hold.state != "cancel_requested" {
		return nil
	}
	var latest *policyRuling
	for _, g := range policyHolds.rulings {
		if g.receipt.ParkID == hold.id && g.command.Action == seam.PolicyParkCancel &&
			(latest == nil || g.seq > latest.seq) {
			latest = g
		}
	}
	return latest
}
