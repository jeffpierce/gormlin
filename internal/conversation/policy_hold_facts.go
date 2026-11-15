package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A policy hold is durable as "policy_hold" facts on the held conversation's
// transcript: opened (identity and the decision inputs the surface shows), one
// line per ruling state, and settled when the hold stops being active. The
// facts settle interrupted work at boot; they never recreate executable grants.
const factPolicyHold = "policy_hold"

const (
	holdFactOpened  = "opened"
	holdFactRuling  = "ruling"
	holdFactSettled = "settled"
)

type policyHoldFact struct {
	Kind        string             `json:"kind"`
	ParkID      seam.OpaqueID      `json:"park_id"`
	OperationID seam.OpaqueID      `json:"operation_id"`
	At          time.Time          `json:"at"`
	Opened      *policyHoldOpened  `json:"opened,omitempty"`
	Ruling      *policyRulingFact  `json:"ruling,omitempty"`
	Settled     *policyHoldSettled `json:"settled,omitempty"`
}

type policyHoldOpened struct {
	Reason  string                `json:"reason"`
	Created time.Time             `json:"created"`
	Owner   policyParkOwner       `json:"owner"`
	Usage   seam.UsageAttemptView `json:"usage"`
	// Historical checkpoint evidence is retained for diagnosis, never permission
	// for a later process to continue the turn.
	Checkpoint *seam.PolicyParkCheckpoint `json:"checkpoint,omitempty"`
	// StopCause names why a later process cannot honor a ruling on this hold.
	StopCause string `json:"stop_cause,omitempty"`
}

type policyRulingFact struct {
	Command  seam.PolicyParkRulingCommand `json:"command"`
	Receipt  seam.PolicyParkRulingReceipt `json:"receipt"`
	Override *seam.PolicyRuleOverride     `json:"override,omitempty"`
}

type policyHoldSettled struct {
	State   string `json:"state"`
	Outcome string `json:"outcome,omitempty"`
	Cause   string `json:"cause,omitempty"`
}

// Stop causes recorded when a hold cannot be continued by a later process.
const (
	holdStopAfterProviderStep = "policy_hold_after_provider_step"
	holdStopGrantInFlight     = "policy_hold_approved_request_in_flight"
	holdStopProcessEnded      = "policy_hold_process_interrupted"
)

func holdStopMessage(cause string) string {
	switch cause {
	case holdStopProcessEnded:
		return "Gormlin stopped while this turn was paused. Running holds and one-shot approvals do not resume after restart. Review the conversation before sending again; an earlier request may have reached the provider."
	case holdStopGrantInFlight:
		return "Gormlin stopped after this turn's request was approved, while it was being sent. The paused turn was closed."
	default:
		return "Gormlin stopped while this turn was paused at a usage ceiling after a model step. The model's stream is gone, so the pause cannot be continued and no ruling is available."
	}
}

func (s *Store) writePolicyHoldFact(conversation seam.OpaqueID, fact policyHoldFact) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	fact.At = time.Now().UTC()
	return files.AppendFact(context.Background(), string(conversation), factPolicyHold, fact)
}

// persistSettled records the hold's inactive state. Caller holds policyHolds.mu.
func (h *policyHold) persistSettled() {
	if h.store == nil {
		return
	}
	err := h.store.writePolicyHoldFact(h.conversation, policyHoldFact{Kind: holdFactSettled, ParkID: h.id, OperationID: h.operation,
		Settled: &policyHoldSettled{State: h.state, Outcome: h.outcome}})
	if err != nil {
		h.store.log.Error("conversation.policy_hold.fact_write_failed", "module", "conversation", "fact", holdFactSettled,
			"park_id", h.id, "operation_id", h.operation, "conversation_id", h.conversation, "cause", err.Error())
	}
}

// persist records the ruling's current receipt. Caller holds policyHolds.mu.
func (g *policyRuling) persist() error {
	if g.store == nil {
		return nil
	}
	fact := policyRulingFact{Command: g.command, Receipt: g.receipt}
	for _, o := range policyHolds.overrides[g.receipt.OperationID] {
		if o.RulingCommandID == g.receipt.CommandID {
			copied := o
			fact.Override = &copied
		}
	}
	return g.store.writePolicyHoldFact(g.owner.ConversationID, policyHoldFact{Kind: holdFactRuling, ParkID: g.receipt.ParkID,
		OperationID: g.receipt.OperationID, Ruling: &fact})
}

func (g *policyRuling) persistLogged() {
	if err := g.persist(); err != nil {
		g.store.log.Error("conversation.policy_hold.fact_write_failed", "module", "conversation", "fact", holdFactRuling,
			"park_id", g.receipt.ParkID, "command_id", g.receipt.CommandID, "operation_id", g.receipt.OperationID,
			"conversation_id", g.owner.ConversationID, "cause", err.Error())
	}
}
