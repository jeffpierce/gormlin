package providerhost

import "github.com/jeffpierce/gormlin/internal/credentialauthority"

// Ordinary activation observes the explicitly enrolled source. Historical or
// expected credential generations are provenance, never startup refusal walls.
func clearGenerationFences(plans []credentialauthority.ActivationPlan) {
	for i := range plans {
		plans[i].Target.HistoricalGeneration = nil
		plans[i].Target.ExpectedGeneration = nil
		plans[i].RequalifyCurrent = false
	}
}
