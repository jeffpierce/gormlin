package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func qualifyAcceptedPolicyProvider(ctx context.Context, q policyParkQueryer, accepted seam.Accepted, view seam.UsageAttemptView) error {
	a, auth := view.Attribution, view.PolicyAuthorization
	if auth == nil || auth.Provider == nil {
		if !sameJSON(accepted.SelectedBinding, a.SelectedBinding) || !sameJSON(accepted.SelectedRouteModel, a.SelectedRouteModel) {
			return policyParkMalformed("accepted_policy_provider_mismatch", nil)
		}
		return nil
	}
	provider := auth.Provider
	if provider.SourceParkID == "" || provider.RulingCommandID == "" || provider.SourceParkID != auth.SourceParkID ||
		provider.RulingCommandID != auth.RulingCommandID || provider.ConfigurationRevision.IsZero() {
		return policyParkMalformed("policy_provider_continuation_identity", nil)
	}
	reader, ok := q.(policyRulingQueryer)
	if !ok {
		return policyParkMalformed("policy_provider_reader_unavailable", nil)
	}
	return config.QualifyPolicyProviderContinuation(ctx, reader, accepted, a, provider.ConfigurationRevision, provider.NativeHome)
}

func withPolicyProvider(auth *seam.PolicyAdmissionAuthorization, provider *seam.PolicyProviderContinuation) *seam.PolicyAdmissionAuthorization {
	if provider != nil {
		copy := *provider
		auth.Provider = &copy
	}
	return auth
}
