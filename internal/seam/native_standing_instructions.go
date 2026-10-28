package seam

// Native instruction metadata identifies host encoding, not model compliance.
// References are immutable evidence; instruction bodies never enter receipts.
const NativeStandingInstructionFormat = "gormlin.standing-agent.v1"

type NativeStandingInstructionState struct {
	Format string `json:"format"`
}
