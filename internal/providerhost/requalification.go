package providerhost

import "github.com/jeffpierce/gormlin/internal/credentialauthority"

// Ordinary activation observes the explicitly enrolled source. Historical or
// expected credential generations are provenance, never startup refusal walls.
// The retained argument keeps the shared builder port during its root-owned join.
func configureCredentialIntent(plans []credentialauthority.ActivationPlan, _ []credentialauthority.ActivationMetadata, _ string) error {
	for i := range plans {
		plans[i].Target.HistoricalGeneration = nil
		plans[i].Target.ExpectedGeneration = nil
		plans[i].RequalifyCurrent = false
	}
	return nil
}
