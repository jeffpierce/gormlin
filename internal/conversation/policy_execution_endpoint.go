package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyExecutionEndpointTx is called from files that hold no Store, so it
// cannot see the registry's per-store claim policy; it reports the claim of the
// operation's active hold.
func policyExecutionEndpointTx(_ context.Context, operationID seam.OpaqueID) (seam.SurfaceEndpoint, bool, error) {
	endpoint, claimed := policyClaimedEndpoint(operationID)
	return endpoint, claimed, nil
}

func policyClaimedEndpoint(operationID seam.OpaqueID) (seam.SurfaceEndpoint, bool) {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if h := policyHolds.activeForOperation(operationID); h != nil && h.claim != nil {
		return *h.claim, true
	}
	return seam.SurfaceEndpoint{}, false
}

func withPolicyProvider(auth *seam.PolicyAdmissionAuthorization, provider *seam.PolicyProviderContinuation) *seam.PolicyAdmissionAuthorization {
	if provider != nil {
		copy := *provider
		auth.Provider = &copy
	}
	return auth
}

// QualifyPolicyProviderRuntime checks a provider newly leased from the live
// configuration for a held turn against the account and payer the turn was
// accepted with, before the message host adopts it. A turn whose hold a Stop
// or Cancel already ended has no active hold and is not resumed. The live
// revision the lease came from needs no comparison: the turn continues under
// the live settings.
func (s *Store) QualifyPolicyProviderRuntime(_ context.Context, actual seam.UsageAttribution, _ seam.ConfigRevision, home seam.NativeHomeAffinity) error {
	policyHolds.mu.Lock()
	h := policyHolds.activeForOperation(actual.OperationID)
	var accepted *seam.Accepted
	if h != nil {
		accepted = h.accepted
	}
	policyHolds.mu.Unlock()
	if accepted == nil {
		return policyParkMalformed("policy_runtime_source_missing", nil)
	}
	if err := config.QualifyPolicyProviderContinuation(*accepted, actual, home); err != nil {
		s.log.Warn("conversation.policy_park.runtime_refused", "module", "conversation", "operation_id", actual.OperationID,
			"park_id", h.id, "accepted_account_id", accepted.SelectedBinding.AccountID, "leased_account_id", actual.SelectedBinding.AccountID,
			"leased_credential_reference_id", actual.CredentialReferenceID, "leased_billing_lane_id", actual.Metadata.BillingLaneID, "error", err)
		return err
	}
	s.log.Debug("conversation.policy_park.runtime_qualified", "module", "conversation", "operation_id", actual.OperationID,
		"park_id", h.id, "account_id", actual.SelectedBinding.AccountID, "credential_reference_id", actual.CredentialReferenceID,
		"billing_lane_id", actual.Metadata.BillingLaneID)
	return nil
}
