package provideractivation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

func copyProviderCommand(input ProviderCommand) (ProviderCommand, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return ProviderCommand{}, failure("provider_command_bounds")
	}
	var cmd ProviderCommand
	if err = json.Unmarshal(raw, &cmd); err != nil {
		return cmd, failure("provider_command_encoding")
	}
	cmd.legacyGrantEncoding = input.legacyGrantEncoding
	cmd.control = input.control
	seen := map[string]bool{}
	sourceMutations := map[string]bool{}
	sourceReferences := map[string]int{}
	for _, plan := range cmd.Credentials {
		if plan.RequalifyCurrent && (plan.Enroll != nil || plan.Replace != nil || plan.Register != nil || plan.Target.HistoricalGeneration != nil) {
			return cmd, failure("requalify_excludes_mutation_or_history")
		}
		if plan.Target.SourceID == "" {
			return cmd, failure("credential_source_identity_required")
		}
		sourceReferences[plan.Target.SourceID]++
		if seen[plan.Target.ReferenceID] || !plan.ConfigRevision.IsZero() {
			return cmd, failure("credential_plan_duplicate_or_revision")
		}
		seen[plan.Target.ReferenceID] = true
		if plan.Enroll != nil || plan.Replace != nil {
			if sourceMutations[plan.Target.SourceID] {
				return cmd, failure("source_mutation_duplicate")
			}
			sourceMutations[plan.Target.SourceID] = true
		}
		if plan.Enroll != nil && !plan.Enroll.ConfigRevision.IsZero() || plan.Replace != nil && !plan.Replace.ConfigRevision.IsZero() || plan.Register != nil && !plan.Register.ConfigRevision.IsZero() {
			return cmd, failure("credential_mutation_revision")
		}
	}
	for source := range sourceMutations {
		if sourceReferences[source] > 1 {
			return cmd, failure("shared_source_mutation_requires_group_preparation")
		}
	}
	cmd.SubjectIntents, err = credentialauthority.NormalizeSubjectPinIntents(cmd.SubjectIntents)
	if err != nil {
		return cmd, err
	}
	for _, intent := range cmd.SubjectIntents {
		if intent.CommandID != string(cmd.Config.CommandID) {
			return cmd, failure("subject_intent_command_mismatch")
		}
	}
	if cmd.legacyGrantEncoding && cmd.Config.CredentialPlanDigest != "" {
		return cmd, nil
	}
	raw, err = providerCredentialPlanBytes(cmd)
	if err != nil {
		return cmd, err
	}
	sum := sha256.Sum256(raw)
	cmd.Config.CredentialPlanDigest = hex.EncodeToString(sum[:])
	return cmd, nil
}
