package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const policyRulingDefaultPageSize = 25
const policyRulingMaxPageSize = 100

// PolicyRulingWork is a ruling with the configuration edit a raise still owes.
type PolicyRulingWork struct {
	Command       seam.PolicyParkRulingCommand `json:"command"`
	Receipt       seam.PolicyParkRulingReceipt `json:"receipt"`
	ConfigCommand *seam.ConfigApplyCommand     `json:"config_command,omitempty"`
}

// rulingLocked finds a ruling of this principal. Caller holds policyHolds.mu.
func rulingLocked(principal, commandID seam.OpaqueID) (*policyRuling, error) {
	g := policyHolds.rulings[commandID]
	if g == nil || g.owner.PrincipalID != principal {
		return nil, catalogError(seam.CodeConversationMissing, "policy_ruling_missing", "The policy park ruling is no longer available.")
	}
	return g, nil
}

func (s *Store) ReadPolicyParkRuling(_ context.Context, principal, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	if s == nil || principal == "" || commandID == "" {
		return seam.PolicyParkRulingReceipt{}, journalError(seam.CodeProtocolUnqualified, "policy_ruling_read_identity", "A conversation principal and ruling command are required.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	g, err := rulingLocked(principal, commandID)
	if err != nil {
		return seam.PolicyParkRulingReceipt{}, err
	}
	return g.receipt, nil
}

func (s *Store) ReadPolicyRulingWork(_ context.Context, principal, commandID seam.OpaqueID) (PolicyRulingWork, error) {
	if s == nil || principal == "" || commandID == "" {
		return PolicyRulingWork{}, journalError(seam.CodeProtocolUnqualified, "policy_ruling_work_identity", "A conversation principal and ruling command are required.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	g, err := rulingLocked(principal, commandID)
	if err != nil {
		return PolicyRulingWork{}, err
	}
	return policyRulingWork(g), nil
}

// ReadPendingPolicyRulings lists raises whose configuration edit is not yet
// observed. A raise superseded by a cancel stays listed until observed.
func (s *Store) ReadPendingPolicyRulings(_ context.Context, principal, afterCommandID seam.OpaqueID, limit int) ([]PolicyRulingWork, bool, error) {
	if s == nil || principal == "" {
		return nil, false, journalError(seam.CodeProtocolUnqualified, "policy_ruling_page_identity", "A conversation principal is required.")
	}
	if limit == 0 {
		limit = policyRulingDefaultPageSize
	}
	if limit < 1 || limit > policyRulingMaxPageSize {
		return nil, false, journalError(seam.CodeProtocolUnqualified, "policy_ruling_page_limit", "The policy ruling page size is outside its supported range.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	items := make([]PolicyRulingWork, 0, limit)
	hasMore := false
	for _, id := range policyHolds.sortedRulingIDs() {
		g := policyHolds.rulings[id]
		if id <= afterCommandID || g.owner.PrincipalID != principal || g.receipt.Action != seam.PolicyParkRaise ||
			(g.receipt.State != "pending" && g.receipt.State != "superseded") || g.receipt.ConfigReceipt != nil {
			continue
		}
		if len(items) == limit {
			hasMore = true
			break
		}
		items = append(items, policyRulingWork(g))
	}
	return items, hasMore, nil
}

func policyRulingWork(g *policyRuling) PolicyRulingWork {
	command := g.command
	command.Endpoint = g.owner.Endpoint
	out := PolicyRulingWork{Command: command, Receipt: g.receipt}
	if command.Action == seam.PolicyParkRaise {
		endpoint := g.owner.Endpoint
		out.ConfigCommand = &seam.ConfigApplyCommand{CommandID: g.receipt.ConfigCommandID, ExpectedRevision: command.ObservedConfigRevision,
			Patch: *command.Raise, Source: "policy_park_ruling", Endpoint: &endpoint}
	}
	return out
}
