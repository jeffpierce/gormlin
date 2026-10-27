package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ClaimPolicyPark hands the held turn's original command and acceptance, with
// its private checkpoint, to the executor of this process. Holds die with the
// process, so there is no dead-owner takeover: the only executor is this one.
func (s *Store) ClaimPolicyPark(_ context.Context, operationID, parkID seam.OpaqueID) (seam.PolicyParkContinuation, error) {
	var zero seam.PolicyParkContinuation
	if s == nil || !s.policyParksEnabled || operationID == "" || parkID == "" || s.currentEndpoint == nil ||
		s.currentEndpoint.EndpointID == "" || s.currentEndpoint.Generation <= 0 || s.currentEndpoint.PrincipalID == "" {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_park_claim_identity", "A policy park and current executor endpoint are required.")
	}
	current := *s.currentEndpoint
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	h := policyHolds.holds[parkID]
	if h == nil || h.operation != operationID || h.principal != current.PrincipalID || !policyParkIsActive(h.state) {
		return zero, policyParkMalformed("policy_park_claim_source_missing", nil)
	}
	if h.state == "resuming" {
		return zero, unsafePolicyParkClaim("policy_park_resuming", "The pending boundary may already have consumed its one-shot grant; reconcile its actual attempt before retrying.")
	}
	if h.command == nil || h.accepted == nil {
		return zero, policyParkMalformed("policy_park_claim_source_not_attached", nil)
	}
	h.claimRevision++
	h.claim = &current
	claimID := seam.NewOpaqueID()
	s.log.Info("conversation.policy_park.claimed", "module", "conversation", "operation_id", operationID, "park_id", parkID,
		"claim_id", claimID, "endpoint_id", current.EndpointID, "endpoint_generation", current.Generation, "claim_count", h.claimRevision)
	return seam.PolicyParkContinuation{ParkID: parkID, ClaimID: claimID, ClaimEndpoint: current, Checkpoint: h.checkpoint,
		Command: *h.command, Accepted: *h.accepted}, nil
}

func unsafePolicyParkClaim(cause, message string) error {
	return seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
}
