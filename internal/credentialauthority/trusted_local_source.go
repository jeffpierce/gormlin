package credentialauthority

// Jeff's ruling B, 2026-09-21 21:30, on the Claude sign-in credentials file:
// "I'm not sure why the old app could handle this fine and we have trouble
// handling claude credentials files. Sounds like someone built theodosian walls
// around a construction site and called it secure when a goddamn credentials
// file local to the machine is not an attack surface we give even the smallest
// of shits about."
//
// A local credential file this host is explicitly enrolled against is TRUSTED.
// This file is the single authoritative definition of that source category and
// of everything the ruling decides about it:
//
//   - The source reads the current token at each use. The authority therefore
//     never fences a route on token material or an expiry it observed once at
//     activation time.
//   - Rotation is invisible. No fingerprint change, no generation bump that
//     needs requalification, no hold, no operator prompt.
//   - A missing, unreadable or expired file makes that one provider's routes
//     unavailable at use with a typed cause, and holds nothing else. Startup
//     never holds on this source, so runtime_state stays active for every other
//     provider.
//   - --requalify-credential is a no-op for this source kind.
//   - No account subject pin is required for it.
//
// Amended into contracts/catalog/provider-host-startup.v1.md,
// credential-requalification.v1.md and provider-account-subject-pin.v1.md.
//
// KindAnthropicVendorObserver is the Claude sign-in file source kind. It is
// declared here rather than in credentialsource because the authority decides
// the fencing policy above and credentialsource imports this package;
// credentialsource.AnthropicVendorObserver aliases this constant so there is one
// spelling of the kind in the product.
const KindAnthropicVendorObserver = "anthropic.vendor-oauth-observer.v1"
const KindCodexVendorObserver = "codex.chatgpt-captured-observer.v1"

const (
	KindGeminiEnvironmentKey    = "gemini.explicit-env-key.v1"
	KindAnthropicEnvironmentKey = "anthropic.explicit-env-key.v1"
	KindOpenAIEnvironmentKey    = "openai.explicit-env-key.v1"
	KindOllamaEnvironmentKey    = "ollama.explicit-env-key.v1"
)

// ReadAtUseSourceKind includes explicitly selected environment locators. Their
// absence during startup is not evidence about their next use, particularly
// while a Dock-launch login-shell environment is still being captured.
func ReadAtUseSourceKind(kind string) bool {
	return TrustedLocalSourceKind(kind) || kind == KindGeminiEnvironmentKey ||
		kind == KindAnthropicEnvironmentKey || kind == KindOpenAIEnvironmentKey || kind == KindOllamaEnvironmentKey
}

// TrustedLocalSourceKind reports whether kind resolves its current credential
// material from a trusted local file at each use, rather than from material
// captured and fenced once at activation.
func TrustedLocalSourceKind(kind string) bool {
	return kind == KindAnthropicVendorObserver || kind == KindCodexVendorObserver
}

// The two bounded causes a trusted local source may report when it reads its
// credential file at request time. They cross the credential handle seam, so
// they are named here and not in the source package. The spellings mirror the
// source-models reply vocabulary (seam.SourceModelsCauseCredentialAbsent and
// seam.SourceModelsCauseCredentialRejected) so one incident reads the same in a
// model listing and on a message route.
const (
	// CauseCredentialAbsent: the enrolled file is missing, unreadable, or holds
	// no sign-in record. Nothing was sent to the vendor.
	CauseCredentialAbsent = "credential_absent"
	// CauseCredentialRejected: the file holds a record whose token has expired.
	// The credential exists and would not be accepted, which is the distinction
	// providerhost/source_models_anthropic_file.go already draws.
	CauseCredentialRejected = "credential_rejected"
)

// relaxTrustedLocalPlan removes the two fences that would make an ordinary
// rotation of a trusted local credential file hold: the historical generation
// pin that providerhost sets for every reference on an ordinary launch
// (internal/providerhost/requalification.go), and an explicit RequalifyCurrent
// request, which has nothing to requalify when the token is read at each use.
//
// The plan's other fences - source, reference, grant and expected generation -
// are untouched: they describe durable rows a file rotation does not change.
func (a *Authority) relaxTrustedLocalPlan(plan ActivationPlan, source SourceRecord) ActivationPlan {
	if !ReadAtUseSourceKind(source.Kind) {
		return plan
	}
	requalifyRequested, historicalPinned := plan.RequalifyCurrent, plan.Target.HistoricalGeneration != nil
	plan.RequalifyCurrent = false
	plan.Target.HistoricalGeneration = nil
	if a == nil || a.log == nil || (!requalifyRequested && !historicalPinned) {
		return plan
	}
	args := []any{
		"module", "credential", "source_kind", source.Kind,
		"credential_reference_id", safeLogID(plan.Target.ReferenceID),
		"account_id", safeLogID(plan.Target.AccountID), "source_id", safeLogID(source.SourceID),
		"source_revision", source.Revision,
		"config_revision", safeLogID(plan.ConfigRevision.String()),
		"requalify_requested", requalifyRequested, "historical_pin_ignored", historicalPinned,
		"ruling", "trusted-local-credential-file",
	}
	if requalifyRequested {
		// The operator asked for this explicitly, so the receipt is available
		// without debug enabled.
		a.log.Info("credential requalification is a no-op for a trusted local credential file", append(args, "receipt", true)...)
		return plan
	}
	a.log.Debug("credential historical pin not enforced against a trusted local credential file", args...)
	return plan
}
