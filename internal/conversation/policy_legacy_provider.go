package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyLegacyPolicyProvider uses the held attempt's attribution, not a
// current settings snapshot, as the missing acceptance provider evidence.
// A re-park may follow another renewed attempt, so walk back to the original.
func qualifyLegacyPolicyProvider(ctx context.Context, accepted seam.Accepted, park seam.OpaqueID, source seam.UsageAttemptView, actual seam.UsageAttribution) error {
	old, err := originalLegacyPolicyUsage(ctx, accepted, park, source)
	if err != nil {
		return err
	}
	if old.SelectedBinding.ExecutionMode == seam.ExecutionModeNativeAgent {
		// Usage attribution does not retain the accepted native-home affinity.
		return legacyPolicyEvidenceUnavailable("policy_legacy_native_home_unavailable")
	}
	if actual.AttemptID == "" || !policyUsageBelongsToAccepted(actual, accepted) || !samePolicyBinding(old.SelectedBinding, actual.SelectedBinding) ||
		actual.CredentialReferenceID != old.CredentialReferenceID || actual.CredentialGeneration <= 0 ||
		actual.EffectiveAuthSource == nil || *actual.EffectiveAuthSource != *old.EffectiveAuthSource ||
		actual.Metadata.VendorID != old.Metadata.VendorID || actual.Metadata.BillingLaneID != old.Metadata.BillingLaneID ||
		actual.Metadata.IntendedClass != old.Metadata.IntendedClass || actual.Metadata.ConfiguredAuthSource != old.Metadata.ConfiguredAuthSource {
		return legacyPolicyEvidenceUnavailable("policy_legacy_provider_changed")
	}
	return nil
}

func originalLegacyPolicyUsage(ctx context.Context, accepted seam.Accepted, park seam.OpaqueID, source seam.UsageAttemptView) (seam.UsageAttribution, error) {
	seen := make(map[seam.OpaqueID]bool)
	for {
		if err := ctx.Err(); err != nil {
			return seam.UsageAttribution{}, err
		}
		a := source.Attribution
		if a.AttemptID == "" || a.AttemptID != park || seen[park] || !policyUsageBelongsToAccepted(a, accepted) {
			return seam.UsageAttribution{}, legacyPolicyEvidenceUnavailable("policy_legacy_attempt_unavailable")
		}
		seen[park] = true
		auth := source.PolicyAuthorization
		if auth == nil || auth.Provider == nil {
			break
		}
		if auth.SourceParkID == "" || auth.Provider.SourceParkID != auth.SourceParkID || auth.RulingCommandID == "" || auth.Provider.RulingCommandID != auth.RulingCommandID {
			return seam.UsageAttribution{}, legacyPolicyEvidenceUnavailable("policy_legacy_chain_unavailable")
		}
		park = auth.SourceParkID
		_, prior, err := readTargetUsage(ctx, park, accepted.OperationID)
		if err != nil {
			return seam.UsageAttribution{}, legacyPolicyEvidenceUnavailable("policy_legacy_chain_unavailable")
		}
		source = prior
	}
	old := source.Attribution
	if old.SelectedBinding != accepted.SelectedBinding || old.SelectedBinding.AccountID == "" || old.SelectedBinding.RouteInstanceID == "" ||
		old.SelectedBinding.RouteTypeID == "" || old.SelectedBinding.VendorModelID == "" || !old.SelectedBinding.ExecutionMode.Valid() ||
		old.CredentialReferenceID == "" || old.CredentialGeneration <= 0 ||
		old.EffectiveAuthSource == nil || *old.EffectiveAuthSource == "" || old.Metadata.VendorID == "" ||
		old.Metadata.BillingLaneID == "" || old.Metadata.IntendedClass == "" || old.Metadata.ConfiguredAuthSource == "" {
		return seam.UsageAttribution{}, legacyPolicyEvidenceUnavailable("policy_legacy_attribution_unavailable")
	}
	return old, nil
}

func policyUsageBelongsToAccepted(a seam.UsageAttribution, accepted seam.Accepted) bool {
	return accepted.State == seam.AcceptanceAccepted && accepted.OperationID != "" && accepted.CommandID != "" && accepted.ConversationID != "" &&
		accepted.StandingAgentID != "" && accepted.ConversationHeadID != "" && accepted.MessageID != "" &&
		a.OperationID == accepted.OperationID && a.CommandID == accepted.CommandID && a.ConversationID == accepted.ConversationID &&
		a.MessageID == accepted.MessageID && a.StandingAgentID == accepted.StandingAgentID && a.HeadID == accepted.ConversationHeadID &&
		a.Generation == accepted.ExpectedConversationGeneration && a.MessageGeneration == accepted.MessageGeneration
}

func samePolicyBinding(a, b seam.BindingCoordinate) bool {
	a.RouteGeneration, b.RouteGeneration = 0, 0
	return a == b
}

func legacyPolicyEvidenceUnavailable(cause string) error {
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message:         "The held turn's original provider evidence is unavailable or differs from the current route. Check the provider and account used for the original turn before continuing.",
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
}
