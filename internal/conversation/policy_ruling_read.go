package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PolicyRulingWork is a ruling with the configuration edit a raise owes.
type PolicyRulingWork struct {
	Command       seam.PolicyParkRulingCommand `json:"command"`
	Receipt       seam.PolicyParkRulingReceipt `json:"receipt"`
	ConfigCommand *seam.ConfigApplyCommand     `json:"config_command,omitempty"`
}

// rulingLocked finds a ruling. Caller holds policyHolds.mu.
func rulingLocked(commandID seam.OpaqueID) (*policyRuling, error) {
	g := policyHolds.rulings[commandID]
	if g == nil {
		return nil, catalogError(seam.CodeConversationMissing, "policy_ruling_missing", "The policy park ruling is no longer available.")
	}
	return g, nil
}

// ReadPolicyRulingWork returns a ruling and, for a Raise, the settings edit the
// controller applies through the config authority.
func (s *Store) ReadPolicyRulingWork(_ context.Context, commandID seam.OpaqueID) (PolicyRulingWork, error) {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	g, err := rulingLocked(commandID)
	if err != nil {
		return PolicyRulingWork{}, err
	}
	return policyRulingWork(g), nil
}

func policyRulingWork(g *policyRuling) PolicyRulingWork {
	command := g.command
	command.Endpoint = g.owner.Endpoint
	out := PolicyRulingWork{Command: command, Receipt: g.receipt}
	if command.Action == seam.PolicyParkRaise {
		endpoint := g.owner.Endpoint
		// The config authority applies the patch to its current revision.
		out.ConfigCommand = &seam.ConfigApplyCommand{CommandID: g.receipt.ConfigCommandID,
			Patch: *command.Raise, Source: "policy_park_ruling", Endpoint: &endpoint}
	}
	return out
}
