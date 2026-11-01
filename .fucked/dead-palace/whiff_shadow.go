// ported from gormlin-app internal/palace/whiff_shadow.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split across whiff_shadow.go (WhiffShadowInput,
// WhiffShadowRecorder, Observe) and whiff_shadow_helpers.go (one-shot entry
// points, segment flattening, the fallback pack stage, small helpers) for
// the 300-line bound. Both parts carry this same header. Otherwise: none;
// pure over WhiffStage/WhiffCandidate.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. Shadow evaluation stays off by default and is
// selected through the debug module, never a source edit.
package palace

const (
	shadowWhiffPromptEligibilityStageName = "prompt_eligibility"

	// shadowWhiffPackStageName matches the render-boundary stage used by the
	// live packer. A shadow observer adds the same boundary when a caller has
	// not supplied one, so a qualified hit can never disappear at the quota
	// without a corresponding over-quota decision.
	shadowWhiffPackStageName = "whiff_pack"

	// A pointer carries a bounded body context, not the whole memory. The
	// hit quota, rather than this presentation bound, is the contract's
	// result limit.
	shadowWhiffSnippetMaxRunes = 280
)

// ObserveWhiff, ObserveWhiffSegments, ObserveSegments, the flattening
// helper, shadowWhiffPackStage and the remaining small helpers live in
// whiff_shadow_helpers.go, split out for the 300-line bound.
