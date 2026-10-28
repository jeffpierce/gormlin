package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyPolicyProviderContinuation checks that a held turn resumed on a newly
// leased provider still charges the account and payer it was accepted with.
// The turn carries those coordinates in its acceptance. The renewed selection
// was made from the live configuration, so every other setting edited while
// the turn was held is simply what it continues under. Each refusal is a
// resume that would bill someone other than the account the operator accepted
// the turn on; the operator sees it as the held turn not resuming, with this
// cause. It reads no configuration and performs no provider I/O.
func QualifyPolicyProviderContinuation(accepted seam.Accepted, actual seam.UsageAttribution, actualNativeHome seam.NativeHomeAffinity) error {
	if actual.SelectedBinding.AccountID != accepted.SelectedBinding.AccountID {
		return continuationProviderError("policy_provider_continuation_account_changed",
			"Settings now send this held turn to a different account than the one it was accepted on, so it was not resumed.")
	}
	expected := accepted.ProviderSnapshot
	if expected == nil {
		// The acceptance pinned no credential, so the account is all it carries.
		return nil
	}
	if actual.CredentialReferenceID != expected.CredentialReferenceID {
		return continuationProviderError("policy_provider_continuation_credential_changed",
			"Settings now sign this held turn in with a different saved credential than the one it was accepted with, so it was not resumed.")
	}
	auth := ""
	if actual.EffectiveAuthSource != nil {
		auth = *actual.EffectiveAuthSource
	}
	if auth != string(expected.EffectiveAuthClass) {
		return continuationProviderError("policy_provider_continuation_auth_class_changed",
			"Settings now sign this held turn in a different way (for example an API key instead of a subscription), so it was not resumed.")
	}
	was, now := expected.Metadata, actual.Metadata
	if was.VendorID != now.VendorID || was.BillingLaneID != now.BillingLaneID || was.IntendedClass != now.IntendedClass ||
		was.ConfiguredAuthSource != now.ConfiguredAuthSource {
		return continuationProviderError("policy_provider_continuation_payer_changed",
			"Settings now bill this held turn to a different provider or billing lane than the one it was accepted on, so it was not resumed.")
	}
	if actual.SelectedBinding.ExecutionMode == seam.ExecutionModeNativeAgent && expected.NativeHome != actualNativeHome {
		return continuationProviderError("policy_provider_continuation_native_home_changed",
			"Settings now run this held turn under a different signed-in account home than the one it was accepted on, so it was not resumed.")
	}
	return nil
}

func continuationProviderError(cause, message string) error {
	return configError(seam.CodePolicyUnavailable, cause, message)
}
