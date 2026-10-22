package seam

// UsageEffectRefusal is emitted only by the usage owner before any possible
// effect write for this attempt. Unknown write/commit errors never implement it.
// It preserves a proven pre-effect refusal without refunding ambiguous effects.
type UsageEffectRefusal interface {
	error
	NoEffectQualified() bool
}
