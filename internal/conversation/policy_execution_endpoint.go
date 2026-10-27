package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// requirePolicyExecutionEndpointTx: execution ownership is the claim of the
// in-process hold when one exists, else the original owner endpoint. The query
// argument is unused; it stays for callers outside this file.
func requirePolicyExecutionEndpointTx(_ context.Context, _ policyParkQueryer, operationID seam.OpaqueID, original, current seam.SurfaceEndpoint) error {
	actual, claimed := policyClaimedEndpoint(operationID)
	if !claimed {
		actual = original
	}
	if actual != current || actual.PrincipalID != original.PrincipalID {
		return catalogError(seam.CodeAttachmentStale, "policy_execution_endpoint_changed", "The pending conversation has a different current executor.")
	}
	return nil
}

// policyExecutionEndpointTx is called from files that hold no Store, so it
// cannot see the registry's per-store claim policy; it reports the claim of the
// operation's active hold.
func policyExecutionEndpointTx(_ context.Context, _ policyParkQueryer, operationID seam.OpaqueID) (seam.SurfaceEndpoint, bool, error) {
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

func (s *Store) requireCurrentPolicyExecutorTx(ctx context.Context, q policyParkQueryer, operationID seam.OpaqueID) error {
	endpoint, claimed, _ := policyExecutionEndpointTx(ctx, q, operationID)
	if !claimed {
		return nil
	}
	if s.currentEndpoint == nil {
		return policyParkMalformed("policy_current_executor_missing", nil)
	}
	return requirePolicyExecutionEndpointTx(ctx, q, operationID, endpoint, *s.currentEndpoint)
}

func validPolicyExecutorEndpoint(e seam.SurfaceEndpoint) bool {
	return e.EndpointID != "" && e.Generation > 0 && e.HostID != "" && e.PrincipalID != ""
}

func withPolicyProvider(auth *seam.PolicyAdmissionAuthorization, provider *seam.PolicyProviderContinuation) *seam.PolicyAdmissionAuthorization {
	if provider != nil {
		copy := *provider
		auth.Provider = &copy
	}
	return auth
}

// qualifyAcceptedPolicyProvider checks that the attempt keeps the semantic
// binding and route/model the operation was accepted with, and that a provider
// continuation names exactly the ruling that authorized it.
func qualifyAcceptedPolicyProvider(_ context.Context, _ policyParkQueryer, accepted seam.Accepted, view seam.UsageAttemptView) error {
	a, auth := view.Attribution, view.PolicyAuthorization
	if !sameJSON(accepted.SelectedBinding, a.SelectedBinding) || !sameJSON(accepted.SelectedRouteModel, a.SelectedRouteModel) {
		return policyParkMalformed("accepted_policy_provider_mismatch", nil)
	}
	if auth == nil || auth.Provider == nil {
		return nil
	}
	p := auth.Provider
	if p.SourceParkID == "" || p.RulingCommandID == "" || p.SourceParkID != auth.SourceParkID ||
		p.RulingCommandID != auth.RulingCommandID || p.ConfigurationRevision.IsZero() {
		return policyParkMalformed("policy_provider_continuation_identity", nil)
	}
	return nil
}

// QualifyPolicyProviderRuntime checks a newly leased candidate against the
// binding the held operation was accepted with before the host adopts it.
func (s *Store) QualifyPolicyProviderRuntime(_ context.Context, actual seam.UsageAttribution, revision seam.ConfigRevision, _ seam.NativeHomeAffinity) error {
	if s == nil || !s.policyParksEnabled {
		return policyParkMalformed("policy_runtime_qualifier_unavailable", nil)
	}
	policyHolds.mu.Lock()
	h := policyHolds.activeForOperation(actual.OperationID)
	var accepted *seam.Accepted
	if h != nil {
		accepted = h.accepted
	}
	policyHolds.mu.Unlock()
	if h == nil || accepted == nil || revision.IsZero() {
		return policyParkMalformed("policy_runtime_source_missing", nil)
	}
	if !sameJSON(accepted.SelectedBinding, actual.SelectedBinding) || !sameJSON(accepted.SelectedRouteModel, actual.SelectedRouteModel) {
		slogPolicy("conversation.policy_park.provider_rejected", "operation_id", actual.OperationID, "park_id", h.id)
		return policyParkMalformed("policy_provider_continuation_binding_mismatch", nil)
	}
	return nil
}
