// ported from the earlier implementation
// ported 2026-09-21
// The one place the landed whiff stages are composed into a single
// involuntary-recall pass, and the only file that knows their ORDER. Ported
// under the tool face (whiff admission belongs to the face,
// and the whiff stage files port under that owner); recall owns the
// arms this pipeline calls and decides nothing about what stirs.
//
// Named splits for the 300-line file limit, each at a function boundary and
// each carrying this same header: whiff_pipeline_run.go (the per-run state and
// the ordered candidate gates) and whiff_pipeline_gather.go (step 4's retrieval
// through recall, the segmenter and the habituation key). Gormlin-native
// companions: whiff_pipeline_budget.go (the run's one report),
// whiff_pipeline_views.go (the run's one ViewSet) and
// whiff_pipeline_qualification.go (what the run keeps from a recall page).
//
// seam adaptation, in one place so no split repeats it:
//   - []*Engine becomes []string, a list of explicitly named databases, plus
//     seam.PalaceRecallService for retrieval and ProjectionSource for the
//     claims snapshot and the candidate bodies. No Engine, DBManager or
//     package-level RecallMany exists in Gormlin.
//   - the earlier per-database engine.authorityClaims() becomes one View per
//     database, acquired at most once per run and released when Run returns,
//     read through GraphAndAuthorityClaims (recall_graph_stage_claims.go). The
//     earlier "one graph for the whole run" guarantee is therefore stronger
//     here, not weaker: one Generation per database for claims AND bodies.
//   - WhiffCandidate.Body has no source on the recall wire —
//     seam.PalaceRecallItem carries a bounded PalaceMemorySummary and "no memory
//     content beyond the bounded summary, and no vector, ever leaves the
//     pipeline". The body is read back from the same View
//     the claims came from, inside internal/palace, so the redundancy gate keeps
//     the candidate text it was written to compare and no content crosses the
//     seam.
//
// divergences:
//   - whiff admission belongs to the tool face; recall consumes
//     candidates. This file owns the order, the quota (through
//     whiff_token_pack.go) and nothing numeric of its own.
//   - seam.RecallOptions carries query TEXT, never a vector, because no vector
//     leaves the pipeline. The in-package RecallService ranks every segment
//     over the run's one ViewSet with a vector the run hands it
//     (recall_pinned.go), so as in the earlier code one prompt costs one
//     batched embedding request: a prose segment's vector is the one
//     segmentation produced (the mean of its blocks' vectors), and the
//     prompt's anchors ride on the same request, where the earlier code gave
//     an anchor query no vector at all (whiff_query_vectors.go). A recall
//     service other than the in-package one is called through the seam per
//     segment and embeds each query text itself.
//   - seam.RecallOptions is the sole request shape and exposes none of the
//     earlier MemoryType/Project/Tag/InstanceID retrieval filters (the same
//     request recall_options.go already recorded), so WhiffPipeline.Recall
//     carries Archive and the graph gates only. ReadOnly is gone entirely: the
//     access bump it guarded is not ported, so an
//     involuntary channel leaves no droppings by construction rather than by
//     flag.
//   - a retrieval call that REFUSES is recorded as a WhiffDecision under stage
//     "retrieval" with the reserved WhiffReasonDegradedFailClosed and marks the
//     run degraded. The earlier RecallMany could not fail, and the reserved
//     reason vocabulary in whiff_contract.go is spec-level and not a leaf's to
//     extend, so the closest honest reserved reason is used rather than a new
//     one. Silence stays explicable.
//   - the SCALE the score-reading stages weigh is resolved in
//     whiff_arm_evidence.go's whiffArmEvidence, which states the evidence in
//     full: the earlier code fed a reciprocal-rank-fusion artifact into a cosine
//     floor, where the arithmetic maximum (3/61) cannot reach 0.60, so its
//     non-anchor admission path was unreachable. This port hands the stages the
//     gate-normalised score of the arm that actually admitted the candidate,
//     which is what recall's gate reads and what
//     the tool face's admission names. A lexical-only candidate is admitted
//     on its own arm; that replaced the earlier fail-closed silence.
package palace

import (
	"context"
	"log/slog"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffSegmentRecallLimit bounds how many candidates ONE segment may pull out
// of the multi-database pool.
//
// This is a WORK bound, not a relevance floor — the floor is
// WhiffAdmissionThreshold() and no number in this file stands in for it. Four
// times the hit quota: a segment's page is now shared by every routed
// database (personal, about, project, shared, extras, sessions, handoff), and
// at twice the quota the merged page cut relevant memories of the smaller
// databases before ranking ever saw them (tools/whiffeval, 2026-12-01).
const whiffSegmentRecallLimit = WhiffMaxHits * 4

// whiffSegmentationStageName labels the receipt this file emits when prose
// segmentation degraded. The segmenter has no WhiffStage face of its own — it
// runs before any candidate exists — so the pipeline records its ruling here
// rather than leaving a degraded run with no explanation for missing prose.
const whiffSegmentationStageName = "segmentation"

// whiffRetrievalStageName labels the receipt for a refused retrieval call. See
// this file's divergence note: the reserved reason vocabulary is not extended.
const whiffRetrievalStageName = "retrieval"

// WhiffPipelineConfig is what the composition root owes the pipeline. Recall is
// the one retrieval path; Source is the projection seam the claims snapshot and
// the candidate bodies are read through; Embedder is the segmenter's, and nil is
// legal and degrades prose to anchors. Databases are always explicitly named by
// the caller — nothing here enumerates the catalog.
type WhiffPipelineConfig struct {
	Recall    seam.PalaceRecallService
	Source    ProjectionSource
	Embedder  Embedder
	Databases []string
	// Secondary databases (sessions, handoff) are searched with the others but
	// may fill at most WhiffSecondaryMaxHits of the payload.
	Secondary []string
	// Extra names the Databases a profile ADDED beyond its routed roles; each
	// brings its own share of the hit cap (whiff_hit_budget.go).
	Extra []string
	Log   *slog.Logger
}

// WhiffPipeline composes the whiff stages into one involuntary-recall pass over
// a fixed set of explicitly named databases.
//
// A pipeline holds no per-prompt state: Run keeps everything it computes on its
// own stack (see whiffRun), so one pipeline may serve concurrent prompts. The
// single exception is Habituation, which is deliberately caller-owned because
// suppressing an unchanged repeat is a memory that has to outlive one turn; it
// guards itself with its own mutex. Run carries no deadline of its own: an
// embedding request is bounded where it is made, by the operator's embedding
// timeout, and only the caller's cancellation ends a run early
// (whiff_pipeline_budget.go).
type WhiffPipeline struct {
	// databases are the explicitly named databases this pipeline may whiff
	// from, in caller order, secondary ones last. A pipeline over none produces
	// silence. secondary is the low-budget subset.
	databases []string
	secondary []string
	extra     []string

	// Skip, when set, reports a memory the caller already showed on this
	// topic (session habituation). It is asked before the pack, so a skipped
	// memory gives its slot to the next ranked one instead of leaving a hole.
	Skip func(database string, memoryID int64) bool

	// recall is the one retrieval path. A nil service produces silence with a
	// degraded retrieval receipt rather than a nil panic.
	recall seam.PalaceRecallService

	// source is the projection seam the claims snapshot and candidate bodies
	// are read through. A nil source means no claims and no bodies: the
	// authority gate then sees an empty snapshot, which is its own
	// no-authored-claims behaviour, and the redundancy gate falls back to the
	// candidate subject.
	source ProjectionSource

	// Segmenter overrides the segmenter used for step 2. Zero means one built
	// from the configured Embedder, which is the ordinary case: one Store, one
	// embedding configuration, one cohort.
	Segmenter *WhiffSegmenter

	// Habituation is the cross-turn suppression state. Zero means a fresh stage
	// per Run, i.e. habituation within one prompt only; a caller that wants a
	// repeated prompt to stop re-firing the same pointer owns the stage and
	// passes it here.
	Habituation *WhiffHabituationStage

	// ContextEmbedder opts the redundancy gate into its SEMANTIC arm.
	//
	// Zero on purpose. ContextRedundancyStage embeds one context unit per Embed
	// call, and contextRedundancyUnits emits the whole context plus every
	// paragraph, sentence and chunk of it — tens to hundreds of SEQUENTIAL round
	// trips on a path that runs on every prompt. With this nil the gate runs its
	// exact-unit arm, which costs nothing and never invents a suppression.
	ContextEmbedder Embedder

	// Recall carries the retrieval selection this pipeline does not set per
	// segment. Query, Limit and the graph gates are set per segment and
	// whatever the caller put there is overwritten: an involuntary channel is
	// un-expanded, and that is not negotiable per call.
	Recall seam.RecallOptions

	embedder Embedder
	log      *slog.Logger
}

// NewWhiffPipeline builds a pipeline over the databases it may whiff from. A
// pipeline over no databases is legal and produces silence, which is the correct
// answer to "what do you remember" asked of nothing.
func NewWhiffPipeline(cfg WhiffPipelineConfig) *WhiffPipeline {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	databases := append([]string(nil), cfg.Databases...)
	var secondary []string
	for _, name := range cfg.Secondary {
		if name != "" && !slices.Contains(databases, name) {
			databases = append(databases, name)
			secondary = append(secondary, name)
		}
	}
	var extra []string
	for _, name := range cfg.Extra {
		if slices.Contains(cfg.Databases, name) && !slices.Contains(extra, name) {
			extra = append(extra, name)
		}
	}
	return &WhiffPipeline{databases: databases, secondary: secondary, extra: extra, recall: cfg.Recall, source: cfg.Source,
		embedder: cfg.Embedder, log: log}
}

// Databases reports the explicitly named databases this pipeline whiffs from,
// for the composition root's own bring-up receipt.
func (p *WhiffPipeline) Databases() []string {
	if p == nil {
		return nil
	}
	return append([]string(nil), p.databases...)
}

// Whiff is the tool face's entry point (internal/toolface's WhiffService): one
// prompt in, the model-facing payload out. The hook supplies no model context —
// it sees the arriving prompt, not the conversation the client already holds —
// so the redundancy gate's context is empty and that gate admits on its own
// stated rule rather than guessing at a transcript. The error is always nil: a
// whiff never fails a turn, and every silence is explicable through Run's
// decisions, which this method logs rather than returns.
func (p *WhiffPipeline) Whiff(ctx context.Context, prompt string) (WhiffPayload, error) {
	observation := p.Run(ctx, prompt, "")
	return observation.Payload, nil
}
