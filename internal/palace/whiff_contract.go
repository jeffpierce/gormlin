// ported from gormlin-app internal/palace/whiff_contract.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: moved from the quarry's Engine-bound whiff engine to
// palace-tool-face.v1.md ownership under ruling 47; types and reserved names
// only, no behavior change to what was already type-only in the quarry.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. R11 relevance floors are contract constants in v1:
// WhiffAdmissionThreshold no longer reads the quarry's mutable
// AutoLinkThreshold package var and instead returns recall's own
// RelevanceDenseFloor (internal/palace/recall_gate.go) directly, per the
// tool-face contract's own instruction that the floor is "that gate's and
// not a second number." See WhiffAdmissionThreshold's comment for this
// leaf's earlier placeholder and why it was replaced once recall_gate.go
// landed. R55 admission is recall's gate by EITHER arm, so WhiffCandidate.Arm
// names which arm cleared it and the score a stage weighs is that arm's
// gate-normalised value (whiff_arm_evidence.go). R56 WhiffMaxHits is 5, ruled;
// the earlier open note is closed below and no second cap exists. R57
// WhiffRenderedHit gains Arm and a match list filled from
// seam.PalaceRecallEvidence so provenance names the arm instead of asserting
// "[?]" about state the pipeline holds. R63 the margin comparison is per arm and
// rendering is arm-major (whiff_gate_margin.go, whiff_render_order.go). R64
// renames that match list MatchedTerms -> MatchedFields, on both the candidate and
// the rendered hit, because fields are the only list the seam publishes. The prime
// authorised each edit to this reserved file for exactly the ruling cited beside
// it and nothing else.
package palace

// whiff_contract.go — the tolerance sheet for the whiff engine, ported under
// palace-tool-face.v1.md (ruling 47). Every tool-face-hook file that touches
// whiff admission produces or consumes the declarations here and nothing
// else, carried forward from the quarry's WAVE-6 contract discipline.
//
// ★ NAMES DECLARED HERE ARE RESERVED, exactly as the quarry stated. A change
// to this file is a spec-level change and goes back to the operator or the
// prime, not into a leaf.
//
// ★★ THE GOVERNING DESIGN INTENT, from the operator, 2026-08-21 (quarry):
//
//	"The whiff should be giving the subject and a snippet of the body with a
//	max of the top 5 hits shown, and a notification if the list of hits got
//	truncated, rather than a strict token budget. The return to the LLM
//	should encourage them to walk the graph edges if needed if the whiff
//	wasn't enough to go on by itself. Because then at least it acts as a
//	real reminder to check the palace to reconcile that, where before, the
//	palace would never be checked."
//
// A WHIFF IS A POINTER, NOT AN ANSWER. SILENCE IS SUCCESS: every stage fails
// closed, and returning nothing is a correct and common outcome, always
// explicable via a WhiffReason.
//
// ★★★ ONE EXCEPTION TO "NAMES DECLARED HERE ARE RESERVED": the three WhiffArm
// values below now REFERENCE internal/seam's arm vocabulary instead of
// respelling it. That is not a spec change — the strings are byte-identical and
// the prime authorised editing this file for exactly the arm work (R57) — it is
// the removal of a second declaration, which docs/claude-code-palace-
// 2f-result-2026-09-22.md records as still open against this file.

import "github.com/jeffpierce/gormlin/internal/seam"

// WhiffMaxHits is the hard ceiling on hits rendered into a single whiff.
// Operator ruling 2026-08-21: a quota, deliberately, in place of a token
// budget. Ported unmodified per the port manifest's palace-tool-face.v1.md
// section ("Types only; WhiffMaxHits = 5 and the stage vocabulary").
//
// ★ CONTRADICTION CLOSED BY RULING (R56, prime, 2026-09-22 00:45): the
// earlier open note here reported that palace-tool-face.v1.md's prose says
// "at most 3 candidates rendered per prompt" while the port manifest
// instructs this file to port WhiffMaxHits = 5 unmodified. The prime ruled
// the manifest/quarry value: "WhiffMaxHits = 5 ... One number, one stage."
// The contract's prose is amended to 5 by the docs owner; this constant is
// the one number and whiff_token_pack.go's pack stage is the one stage that
// enforces it. No second cap exists anywhere: internal/toolface/hook.go's
// DefaultHookRecallLimit is a historical HookOptions knob name that applies
// no numeric cap, and the face renders exactly the WhiffPayload.Hits the
// pack already bounded.
const WhiffMaxHits = 5

// WhiffArm names which retrieval arm's own evidence cleared
// palace-recall.v1.md's gate for one candidate. It is the arm the gate
// accepted by, in the gate's own precedence order (DecideRelevance in
// recall_gate.go: anchor, then dense, then lexical), never a guess and never
// a second classification of the same evidence.
//
// An empty WhiffArm means the candidate carried no per-arm evidence at all —
// a genuinely unobserved arm, which is the ONLY state the face may render as
// unknown (R57).
type WhiffArm string

// The three values ARE internal/seam/palace_recall_arms.go's strings, referenced
// rather than respelled: that file is the one declaration of the arm vocabulary
// (its own header says these constants "are now the typed domain form OF these
// strings rather than a second spelling of them"), and a local literal here would
// be the second spelling it exists to remove. The typing is what this file adds.
const (
	WhiffArmDense   WhiffArm = seam.PalaceRecallArmDense
	WhiffArmLexical WhiffArm = seam.PalaceRecallArmLexical
	WhiffArmAnchor  WhiffArm = seam.PalaceRecallArmAnchor
)

// WhiffReason explains exactly one admission or rejection decision. Silence
// is never bare: every suppressed candidate carries the reason it was
// suppressed.
type WhiffReason string

const (
	// Admissions.
	WhiffReasonAdmittedThreshold   WhiffReason = "admitted_at_autolink_threshold"
	WhiffReasonAdmittedExactAnchor WhiffReason = "admitted_exact_anchor_rescue"

	// Suppressions, one per cause. Each is owned by exactly one tool-face-hook
	// stage file.
	WhiffReasonPromptIneligible   WhiffReason = "prompt_ineligible"
	WhiffReasonContextRedundant   WhiffReason = "context_already_contains"
	WhiffReasonBelowThreshold     WhiffReason = "below_autolink_threshold"
	WhiffReasonAmbiguousMargin    WhiffReason = "top_candidates_ambiguous"
	WhiffReasonSupersededAlone    WhiffReason = "superseded_would_inject_alone"
	WhiffReasonDuplicateCollapsed WhiffReason = "duplicate_of_canonical"
	WhiffReasonHabituated         WhiffReason = "unchanged_repeat_suppressed"
	WhiffReasonDegradedFailClosed WhiffReason = "degraded_embedder_fail_closed"
	WhiffReasonOverQuota          WhiffReason = "beyond_max_hits"
)

// WhiffAdmissionThreshold reports the score floor a candidate must clear.
//
// palace-tool-face.v1.md's own prose: a whiff candidate's floor "is that
// gate's [palace-recall.v1.md's] and not a second number." This file
// originally could not honor that literally — recall_gate.go had not
// landed in this worktree at the start of this port, so no importable
// recall constant existed yet — and carried a local placeholder equal to
// the same 0.60 that config-field-catalog.v1.json's
// palace.similarity.threshold default and the quarry's DefaultAutoLinkThreshold
// already used. recall_gate.go has since landed with RelevanceDenseFloor =
// 0.60 (ruling 11, "contract constants in v1"), a cosine floor exactly as
// the quarry's AutoLinkThreshold was — so this now imports it directly
// rather than restating the number, which is what the contract's prose
// asked for. No second constant remains.
func WhiffAdmissionThreshold() float64 { return RelevanceDenseFloor }

// WhiffCandidate is one memory under consideration, before any stage has
// ruled.
type WhiffCandidate struct {
	Database string
	MemoryID int64
	Subject  string
	Body     string

	// Score is the GATE-NORMALISED score of the arm that admitted this
	// candidate, never recall's fused rank artifact (R55): the raw cosine for
	// the dense arm, the BM25F score over its own floor for the lexical arm.
	// See whiff_arm_evidence.go for the derivation and for why one number has
	// to serve both arms here.
	Score float64

	// Arm is the arm whose evidence cleared recall's gate, and MatchedFields is
	// the lexical arm's own match list (R57). Both come straight off
	// seam.PalaceRecallEvidence; an absent arm stays empty rather than being
	// filled in with a default.
	Arm           WhiffArm
	MatchedFields []string

	// ExactAnchor is true when this candidate was reached by exact-identifier
	// evidence, which is independently qualifying and length-independent. It is
	// exactly Arm == WhiffArmAnchor; the bool is kept because every score-reading
	// stage already branches on it.
	ExactAnchor bool

	// SegmentIndex identifies which segment of the prompt produced this
	// candidate. A turn is segmented before retrieval; a blob is never
	// embedded whole.
	SegmentIndex int
}

// WhiffDecision is one stage's ruling on one candidate. Admit is never
// implied: a stage that does not explicitly admit has suppressed.
type WhiffDecision struct {
	Stage   string
	Admit   bool
	Reason  WhiffReason
	Applied float64 // the threshold actually applied, for receipts
}

// WhiffStage is a single admission gate. Stages compose in order; the
// pipeline does not need to know any stage's internals.
type WhiffStage interface {
	Name() string
	Evaluate(c *WhiffCandidate) WhiffDecision
}

// WhiffRenderedHit is one hit as presented to the model: subject plus a
// snippet, never the whole body.
//
// Arm and MatchedFields are the retrieval provenance the face renders (R57; the
// field was named MatchedTerms until R64 renamed it to what it has always held).
// palace-tool-face.v1.md requires that provenance name "the arm that matched and,
// for the lexical arm, the fields the lexical arm matched (BM25FMatchedFields)" —
// R64's amendment of that sentence's earlier "the query terms actually found" —
// and that "an unknown arm renders as unknown, never fabricated". Before R57 the
// rendered hit carried neither, so internal/toolface/whiff_render.go's
// provenanceTag rendered "[?]" for every hit and asserted an unknown the pipeline
// was holding. Score stays on the struct for receipts and is still never
// rendered; the ORDER hits are rendered in is arm-major then score within arm
// (R63, internal/palace/whiff_render_order.go), not the Score alone.
type WhiffRenderedHit struct {
	Database   string
	MemoryID   int64
	Subject    string
	Snippet    string
	Score      float64
	AdmittedBy WhiffReason

	// Arm is empty only when the candidate genuinely carried no per-arm
	// evidence; that is the one case the face may render as unknown.
	Arm           WhiffArm
	MatchedFields []string
}

// WhiffPayload is what reaches the model. An empty Hits slice is a normal,
// frequent, correct result.
type WhiffPayload struct {
	Hits []WhiffRenderedHit

	// Truncated reports that qualified hits existed beyond WhiffMaxHits.
	// Operator ruling: truncation is ANNOUNCED, never silent.
	Truncated       bool
	TruncatedCount  int
	GraphWalkInvite bool
}

// WhiffObservation is the shadow-mode record: what WOULD have been
// injected, with every stage decision, without injecting anything.
type WhiffObservation struct {
	PromptSegments int
	Considered     int
	Decisions      []WhiffDecision
	Payload        WhiffPayload
	Degraded       bool
}
