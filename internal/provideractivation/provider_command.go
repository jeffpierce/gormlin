package provideractivation

import (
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
	cmd.control = input.control
	cmd.material = input.material
	cmd.delta = input.delta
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
	return cmd, nil
}

// WithMaterial attaches a private preparation candidate, excluded from wire copies.
func (c ProviderCommand) WithMaterial(m *credentialauthority.PreparedMaterial) ProviderCommand {
	c.material = m
	return c
}

func validateCommandMaterial(c ProviderCommand) error {
	if c.material == nil {
		return nil
	}
	for _, ref := range c.Config.Desired.Credentials {
		for _, route := range c.Config.Desired.Routes {
			if route.CredentialID == ref.ID && route.AccountID == ref.AccountID && c.material.Matches(ref.SourceID, ref.AccountID, route.TypeID) {
				return nil
			}
		}
	}
	return failure("prepared_material_command_identity_mismatch")
}
