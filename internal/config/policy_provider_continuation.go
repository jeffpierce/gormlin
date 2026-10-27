package config

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyPolicyProviderContinuation verifies that a resumed operation still
// selects the accepted provider identity while using the current credential
// and route generations. It is read-only and performs no provider I/O.
func QualifyPolicyProviderContinuation(ctx context.Context, q PolicyRulingReceiptReader, accepted seam.Accepted, actual seam.UsageAttribution, actualConfigRevision seam.ConfigRevision, actualNativeHome seam.NativeHomeAffinity) error {
	if q == nil {
		return continuationProviderError("policy_provider_continuation_reader_missing", "The accepted provider configuration cannot be read.")
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.ProviderSnapshot == nil || !continuationIdentityMatches(accepted, actual) {
		return continuationProviderError("policy_provider_continuation_acceptance_unqualified", "The resumed request does not match its accepted operation identity.")
	}
	if accepted.ConfigRevision.IsZero() || actual.ConfigRevision.IsZero() || !sameConfigRevision(accepted.ConfigRevision, actual.ConfigRevision) {
		return continuationProviderError("policy_provider_continuation_provenance_mismatch", "The resumed request does not retain its accepted configuration provenance.")
	}
	acceptedRevision, ok := numericConfigRevision(accepted.ConfigRevision)
	if !ok {
		return continuationProviderError("policy_provider_continuation_accepted_revision_invalid", "The accepted provider configuration revision is unavailable.")
	}
	currentRevision, ok := numericConfigRevision(actualConfigRevision)
	if !ok {
		return continuationProviderError("policy_provider_continuation_current_revision_invalid", "The current provider configuration revision is unavailable.")
	}
	// Superseded configurations are not kept, so both revisions must be the
	// live one (see join_needs_config.go).
	oldSnapshot, err := ReadRevisionTx(ctx, nil, acceptedRevision)
	if err != nil {
		return continuationProviderError("policy_provider_continuation_accepted_revision_unavailable", "The accepted provider configuration snapshot is unavailable.")
	}
	currentSnapshot, err := ReadRevisionTx(ctx, nil, currentRevision)
	if err != nil {
		return continuationProviderError("policy_provider_continuation_current_revision_unavailable", "The current provider configuration snapshot is unavailable.")
	}
	if err = qualifyContinuationSelection(oldSnapshot.Config, currentSnapshot.Config, accepted, actual, actualConfigRevision, actualNativeHome); err != nil {
		return err
	}
	return nil
}

func continuationIdentityMatches(accepted seam.Accepted, actual seam.UsageAttribution) bool {
	return accepted.CommandID != "" && accepted.CommandID == actual.CommandID && accepted.OperationID != "" && accepted.OperationID == actual.OperationID &&
		accepted.TraceID != "" && accepted.TraceID == actual.TraceID && accepted.ConversationID != "" && accepted.ConversationID == actual.ConversationID &&
		accepted.ConversationHeadID != "" && accepted.ConversationHeadID == actual.HeadID &&
		accepted.ExpectedConversationGeneration == actual.Generation && accepted.MessageID != "" && accepted.MessageID == actual.MessageID &&
		accepted.MessageGeneration == actual.MessageGeneration && accepted.StandingAgentID != "" && accepted.StandingAgentID == actual.StandingAgentID &&
		accepted.Causal.CommandID == accepted.CommandID && accepted.Causal.ConversationID == accepted.ConversationID &&
		accepted.Causal.ConversationHeadID == accepted.ConversationHeadID && accepted.Causal.MessageID == accepted.MessageID &&
		accepted.Causal.MessageGeneration == accepted.MessageGeneration
}

func sameConfigRevision(a, b seam.ConfigRevision) bool {
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func numericConfigRevision(revision seam.ConfigRevision) (uint64, bool) {
	n, err := strconv.ParseUint(revision.String(), 10, 64)
	return n, err == nil && n > 0
}

func continuationProviderError(cause, message string) error {
	return configError(seam.CodePolicyUnavailable, cause, message)
}
