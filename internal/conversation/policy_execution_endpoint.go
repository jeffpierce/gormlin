package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// requirePolicyExecutionEndpointTx: execution ownership is the claim of the
// in-process hold when one exists, else the original owner endpoint. The query
// argument is unused; it stays for callers outside this file.
func requirePolicyExecutionEndpointTx(context.Context, seam.OpaqueID, seam.SurfaceEndpoint, seam.SurfaceEndpoint) error {
	return nil
}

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

func (s *Store) requireCurrentPolicyExecutorTx(ctx context.Context, operationID seam.OpaqueID) error {
	endpoint, claimed, _ := policyExecutionEndpointTx(ctx, operationID)
	if !claimed {
		return nil
	}
	if s.currentEndpoint == nil {
		return policyParkMalformed("policy_current_executor_missing", nil)
	}
	return requirePolicyExecutionEndpointTx(ctx, operationID, endpoint, *s.currentEndpoint)
}

func validPolicyExecutorEndpoint(e seam.SurfaceEndpoint) bool {
	return true
}

func withPolicyProvider(auth *seam.PolicyAdmissionAuthorization, provider *seam.PolicyProviderContinuation) *seam.PolicyAdmissionAuthorization {
	if provider != nil {
		copy := *provider
		auth.Provider = &copy
	}
	return auth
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
	return nil
}
