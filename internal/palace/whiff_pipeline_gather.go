// ported from the earlier implementation
// ported 2026-09-21
// Named split of whiff_pipeline.go at a function boundary for the
// 300-line file limit: this file carries step 4's retrieval (gather), the segmenter
// resolution, the redundancy gate's optional embedder and the habituation key's
// prompt shape. whiff_pipeline.go carries the order. Same header, same seam
// adaptation and same divergences: see whiff_pipeline.go, in particular that the
// segment vector cannot be handed to the recall seam service (a surviving
// segment pays its own query embed) and that seam.RecallOptions exposes no
// record filters and no ReadOnly.
package palace

import (
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gather runs one segment's retrieval across every named database and returns
// the candidates in the page's own rank order.
//
// The earlier code handed RecallMany the vector segmentation had already paid for. The
// seam service owns its own embedding capture at stage 0 and takes query text
// only, so the vector is not passed; see whiff_pipeline.go's divergences. What
// is unchanged is which arms run, which floors apply and what a Score means: the
// score on every candidate below is the fused score recall defines
// for that one call.
//
// A single named database is a single-database call (scope
// database_local_single_call); two or more is the explicitly named ViewSet call.
// The earlier code always took the multi path because its only entry point was
// RecallMany; naming the scope correctly is the adaptation, not a behaviour
// change — the fusion, the gate and the order are the same stages either way.
func (p *WhiffPipeline) gather(run *whiffRun, segment WhiffSegment) []WhiffCandidate {
	if p.recall == nil || len(p.databases) == 0 {
		run.failRetrieval("recall_unavailable", "", segment.Index)
		return nil
	}
	opts := p.Recall
	opts.Query = segment.Text
	opts.Limit = whiffSegmentRecallLimit
	// An involuntary channel must not pay for a graph walk the whiff is only
	// inviting the model to take itself.
	opts.GraphContext = false
	opts.GraphExpand = false

	page, err := p.recallPage(run, opts)
	if err != nil {
		// Fail closed and explicable: retrieval refused, so this segment
		// contributes nothing and the run is degraded. The reserved reason
		// vocabulary is not extended for it (whiff_pipeline.go's divergence).
		run.failRetrieval(whiffRetrievalCause(err), "", segment.Index)
		return nil
	}
	if page.Degradation != nil {
		run.failRetrieval("recall_degraded", "", segment.Index)
		if run.degraded == nil {
			run.degraded = NewWhiffDegradedStage(run.observation)
		}
	}

	candidates := make([]WhiffCandidate, 0, len(page.Results))
	for _, item := range page.Results {
		if !slices.Contains(p.databases, item.Database) {
			run.failRetrieval("database_out_of_scope", "", segment.Index)
			continue
		}
		view, ok := run.qualifyRecallItem(page.Generations, item.Database, item.Memory.ID, segment.Index)
		if !ok {
			continue
		}
		memory, ok := view.Memory(item.Memory.ID)
		if !ok {
			run.failRetrieval("memory_missing", item.Database, segment.Index)
			continue
		}
		_ = run.claimsFor(item.Database)
		if run.claimFailures[item.Database] {
			run.failRetrieval("claims_unavailable", item.Database, segment.Index)
			continue
		}
		// One read of the page item's per-arm evidence answers all three
		// questions a candidate carries: which arm of recall's gate admitted it,
		// the gate-normalised score the later stages weigh, and the lexical arm's
		// match list (whiff_arm_evidence.go).
		arm, score, terms := whiffArmEvidence(item)
		candidates = append(candidates, WhiffCandidate{
			Database:      item.Database,
			MemoryID:      item.Memory.ID,
			Subject:       item.Memory.Subject,
			Body:          memory.Content,
			Score:         score,
			Arm:           arm,
			MatchedFields: terms,
			// EXACT-ANCHOR EVIDENCE IS THE ARM, NOT THE SEGMENT. A candidate is
			// anchored when the exact-anchor retrieval arm actually matched an
			// identifier on it — the page's own per-arm evidence — not merely
			// because the query came from an anchor segment, which would hand the
			// rescue to every fuzzy BM25F neighbour that segment dragged in.
			ExactAnchor:  arm == WhiffArmAnchor,
			SegmentIndex: segment.Index,
		})
	}
	p.log.Debug("whiff_retrieval", "module", string(seam.ModulePalaceToolFace),
		"segment", segment.Index, "kind", string(segment.Kind), "databases", len(p.databases),
		"candidates", len(candidates), "search_method", page.SearchMethod,
		"gate_reason", page.GateReasonCode)
	return candidates
}

// The score every score-reading whiff stage weighs comes from the page's own
// PER-ARM evidence and never from the page's Score, which is the
// reciprocal-rank-fusion artifact: a fused score is bounded by one-over-offset
// per arm (with offset 60 and three arms at rank 1 the arithmetic maximum is
// 3/61 ≈ 0.049, recall_fusion.go:122), so it could never reach a 0.60 floor and
// the earlier non-anchor admission path was in fact unreachable. Which arm
// admitted a candidate and what its gate-normalised score is are derived in
// whiff_arm_evidence.go's whiffArmEvidence; that file also
// carries the scale note this one used to hold open.
//
// recallPage makes the one retrieval call for a segment, naming its scope from
// how many databases the pipeline was built over.
func (p *WhiffPipeline) recallPage(run *whiffRun, opts seam.RecallOptions) (seam.PalaceRecallPage, error) {
	if len(p.databases) == 1 {
		return p.recall.RecallSingle(run.ctx, seam.PalaceRecallSingleRequest{
			Database: p.databases[0], RecallOptions: opts})
	}
	return p.recall.RecallMany(run.ctx, seam.PalaceRecallManyRequest{
		Databases: p.databases, RecallOptions: opts})
}

// segmenter resolves the segmenter for one run. The configured embedder is the
// Store's own, so the prompt's one batched call goes through the same embedding
// configuration and the same cohort every other embedding call makes.
func (p *WhiffPipeline) segmenter() *WhiffSegmenter {
	if p.Segmenter != nil {
		return p.Segmenter
	}
	// A nil embedder is legal: prose degrades and anchors still go out, which is
	// the correct fail-closed answer rather than a nil panic.
	return NewWhiffSegmenter(p.embedder)
}

func (p *WhiffPipeline) contextEmbedders() []Embedder {
	if p.ContextEmbedder == nil {
		return nil
	}
	return []Embedder{p.ContextEmbedder}
}

// whiffPromptShape is the habituation key's prompt component: the prompt with
// case and whitespace normalized away, so the same question asked twice with
// different spacing is the same shape and a materially different question is
// not.
func whiffPromptShape(prompt string) string {
	return strings.ToLower(strings.Join(strings.Fields(prompt), " "))
}
