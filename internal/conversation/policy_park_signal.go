package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadPolicyParkSignal is the live message-host port: the hold's state and,
// once a ruling made it ready, the resume reference. It reads no checkpoint.
func (s *Store) ReadPolicyParkSignal(_ context.Context, operationID, parkID seam.OpaqueID) (seam.PolicyParkSignal, error) {
	var out seam.PolicyParkSignal
	if s == nil || !s.policyParksEnabled || operationID == "" || parkID == "" || s.currentEndpoint == nil ||
		s.currentEndpoint.EndpointID == "" || s.currentEndpoint.PrincipalID == "" {
		return out, journalError(seam.CodeProtocolUnqualified, "policy_park_signal_identity", "A policy park and current conversation endpoint are required.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	h := policyHolds.holds[parkID]
	if h == nil || h.operation != operationID || h.principal != s.currentEndpoint.PrincipalID {
		return out, policyParkMalformed("policy_park_signal_source_missing", nil)
	}
	out = seam.PolicyParkSignal{ParkID: parkID, OperationID: operationID, State: h.state}
	if h.state != "ready" {
		return out, nil
	}
	g := policyHolds.activeRuling(parkID)
	if g == nil || g.receipt.State != "ready" || g.receipt.AuthorizedAttemptID != "" ||
		(g.receipt.Action != seam.PolicyParkSendOnce && g.receipt.Action != seam.PolicyParkRaise) {
		return seam.PolicyParkSignal{}, policyParkMalformed("policy_park_signal_ready_ruling_invalid", nil)
	}
	out.Resume = &seam.PolicyParkResume{ParkID: parkID, RulingCommandID: g.receipt.CommandID}
	return out, nil
}

var _ seam.PolicyParkSignalReader = (*Store)(nil)
