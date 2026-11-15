package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
func (s *Store) QualifyPolicyProviderRuntime(ctx context.Context, actual seam.UsageAttribution, _ seam.ConfigRevision, home seam.NativeHomeAffinity) error {
	policyHolds.mu.Lock()
	h := policyHolds.activeForOperation(actual.OperationID)
	var accepted *seam.Accepted
	var source seam.UsageAttemptView
	if h != nil {
		accepted = h.accepted
		source = h.usage
	}
	policyHolds.mu.Unlock()
	if accepted == nil {
		return policyParkMalformed("policy_runtime_source_missing", nil)
	}
	var err error
	if accepted.ProviderSnapshot == nil {
		err = qualifyLegacyPolicyProvider(ctx, *accepted, h.id, source, actual)
	} else {
		err = config.QualifyPolicyProviderContinuation(*accepted, actual, home)
	}
	if err != nil {
		s.log.Warn("conversation.policy_park.runtime_refused", "effect", "the parked turn does not resume on the leased account", "module", "conversation", "operation_id", actual.OperationID,
			"park_id", h.id, "accepted_account_id", accepted.SelectedBinding.AccountID, "leased_account_id", actual.SelectedBinding.AccountID,
			"leased_credential_reference_id", actual.CredentialReferenceID, "leased_billing_lane_id", actual.Metadata.BillingLaneID, "error", err)
		return err
	}
	// The evidence read can outlive a Stop or Cancel. Do not qualify a
	// continuation for a hold that ended while that read was in flight.
	policyHolds.mu.Lock()
	stillActive := policyHolds.activeForOperation(actual.OperationID) == h && h.accepted == accepted
	policyHolds.mu.Unlock()
	if !stillActive {
		return policyParkMalformed("policy_runtime_source_missing", nil)
	}
	s.log.Debug("conversation.policy_park.runtime_qualified", "module", "conversation", "operation_id", actual.OperationID,
		"park_id", h.id, "account_id", actual.SelectedBinding.AccountID, "credential_reference_id", actual.CredentialReferenceID,
		"billing_lane_id", actual.Metadata.BillingLaneID)
	return nil
}
