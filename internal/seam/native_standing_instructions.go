package seam

// Native instruction metadata identifies host encoding, not model compliance.
// References are immutable evidence; instruction bodies never enter receipts.
const NativeStandingInstructionFormat = "gormlin.standing-agent.v1"
const MaxLegacyAgentDefinitions = 128
const MaxLegacyAgentInstructionBytes = 256 * 1024

type NativeAgentDefinitionRef struct {
	Definition     AcceptedAgentDefinition `json:"definition"`
	ConfigRevision ConfigRevision          `json:"config_revision"`
}

type NativeStandingInstructionState struct {
	Format            string                     `json:"format"`
	LegacyDefinitions []NativeAgentDefinitionRef `json:"legacy_definitions,omitempty"`
}
