package conversation

import (
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainGrantTransition is an authorization boundary, not a best-effort UI
// update. Callers hold policyHolds.mu. No candidate authorizes an effect until
// its transcript append acknowledges durability. A failed append may have
// written: quarantine this grant rather than expose its previous ready state.
func retainGrantTransition(h *policyHold, g *policyRuling, receipt seam.PolicyParkRulingReceipt) error {
	receipt.UpdatedAt = time.Now().UTC()
	candidate := *g
	candidate.receipt = receipt
	if err := candidate.persist(); err != nil {
		g.receipt.State, g.receipt.Cause = "failed", "policy_grant_consumption_unconfirmed"
		g.receipt.UpdatedAt = receipt.UpdatedAt
		if h.state == "ready" {
			h.state = "resuming"
		}
		h.reason, h.updated = g.receipt.Cause, receipt.UpdatedAt
		h.revision++
		policyParkChanged()
		if g.store != nil {
			g.store.log.Error("conversation.policy_grant.transition_unconfirmed", "module", "conversation", "receipt", true,
				"park_id", h.id, "command_id", receipt.CommandID, "attempt_id", receipt.AuthorizedAttemptID,
				"requested_state", receipt.State, "provider_effect_authorized", false, "cause", err.Error())
		}
		return errors.Join(unsafePolicyParkClaim("policy_grant_consumption_unconfirmed",
			"Recording this one-shot approval was not confirmed. The turn was stopped rather than reusing the approval."), err)
	}
	g.receipt = receipt
	return nil
}
