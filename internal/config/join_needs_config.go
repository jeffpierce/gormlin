package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// join_needs_config.go lists what the config leaf could not finish inside its
// own files. Each item is a callable that fails at the cause.

// errPolicyRulingReceiptsDeleted is returned by ReadPolicyRulingReceipt: the
// policy ruling code (internal/conversation, owner of policy_override_read.go
// and policy_ruling_raise.go) still asks config for a retained config receipt.
// A ruling now has to carry its own rule (the typed patch) instead.
func errPolicyRulingReceiptsDeleted() error {
	return configError(seam.CodePolicyUnavailable, "policy_ruling_config_receipt_deleted",
		"Settings actions are no longer retained, so a ceiling ruling cannot be checked against one.")
}

// Continuation across a settings change: QualifyPolicyProviderContinuation
// compares the configuration an operation was accepted under with the current
// one. Only the live configuration is kept, so a resume after a settings change
// is refused with policy_provider_continuation_accepted_revision_unavailable.
// internal/conversation (policy resume) must carry the accepted provider
// coordinates it needs instead of asking config for an old revision.
