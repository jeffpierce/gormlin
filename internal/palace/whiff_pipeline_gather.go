// ported from the earlier implementation
// ported 2026-09-21
// Named split of whiff_pipeline.go at a function boundary for the
// 300-line file limit: this file carries step 4's retrieval (prepare, gather),
// the segmenter resolution, the redundancy gate's optional embedder and the
// habituation key's prompt shape. whiff_pipeline.go carries the order. Same
// header, same seam adaptation and same divergences: see whiff_pipeline.go, in
// particular that seam.RecallOptions exposes no record filters and no ReadOnly.
package palace

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepare readies one run's retrieval. It takes the run's one ViewSet and,
// while the Store hands it out, settles every segment's query vector
// (whiff_query_vectors.go) when the recall service can rank over Views it is
// handed. A recall service that cannot is called through the seam per segment,
// as before, and acquires its own View each time; the run's set then serves
// only claims and bodies.
func (p *WhiffPipeline) prepare(run *whiffRun, queries []WhiffSegment, anchors *whiffAnchorBatch) {
	pending := run.startAcquire(p.databases)
	pinned, canPin := p.recall.(whiffPinnedRecall)
	if canPin && pending != nil {
		embedStarted := time.Now()
		run.vectors, run.profile = whiffQueryVectors(run.ctx, pinned, queries, anchors)
		run.report.observeStage(whiffStageQueryEmbed, time.Since(embedStarted))
		run.report.queryVectors = len(run.vectors)
	}
	run.finishAcquire(pending)
	run.report.views = "per_call"
	if canPin && run.set != nil {
		run.pinned, run.report.views = pinned, "held"
	}
	if run.set != nil {
		for _, gen := range run.set.Generations() {
			run.report.generations = append(run.report.generations,
				fmt.Sprintf("%s:%d/%s", gen.Database, gen.Sequence, projectionDigestPrefix(gen.Digest)))
		}
	}
}

// gather runs one segment's retrieval across every named database and returns
// the candidates in the page's own rank order, and whether the retrieval ran
// to completion.
//
// The score on every candidate below is the fused score recall defines for
// that one call, and which arms run and which floors apply are recall's: a
// single named database is a single-database call (scope
// database_local_single_call); two or more is the explicitly named merge.
func (p *WhiffPipeline) gather(run *whiffRun, segment WhiffSegment) ([]WhiffCandidate, bool) {
	if p.recall == nil || len(p.databases) == 0 {
		run.failRetrieval("recall_unavailable", "", segment.Index)
		return nil, false
	}
	if run.viewsFailed {
		return nil, false
	}
	opts := p.Recall
	opts.Query = whiffRecallQuery(segment.Text)
	opts.Limit = whiffSegmentRecallLimit
	// An involuntary channel must not pay for a graph walk the whiff is only
	// inviting the model to take itself.
	opts.GraphContext = false
	opts.GraphExpand = false

	// The segment's recall unit carries its index. Protected terms include the
	// whole prompt's credential spans and those of the text recall tokenizes.
	source := run.admissionSource(segment, opts.Query)
	retrievalStarted := time.Now()
	page, err := p.recallPage(withRecallSegment(run.ctx, segment), run, opts)
	run.report.observeStage(whiffStageRecall, time.Since(retrievalStarted))
	if err != nil {
		if run.ctx.Err() != nil {
			// The caller cancelled; the run reports that.
			return nil, false
		}
		// Fail closed and explicable: retrieval refused, so this segment
		// contributes nothing and the run is degraded. The reserved reason
		// vocabulary is not extended for it (whiff_pipeline.go's divergence).
		run.failRetrieval(whiffRetrievalCause(err), "", segment.Index)
		return nil, false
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
		memory, ok := run.qualifyRecallItem(item, segment.Index)
		if !ok {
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
		// A lexical-only candidate must match 2+ distinct terms or 2+ fields
		// (whiff_lexical_admission.go, gormlin_bugs:54); every decision logs.
		if !p.admitWhiffCandidate(run, source, item, arm, page.Degradation != nil) {
			continue
		}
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
		"gate_reason", page.GateReasonCode, "views", run.report.views)
	return candidates, true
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
// recallPage makes the one retrieval call for a segment: over the run's own
// Views with the run's batch vector when recall can take them, otherwise
// through the seam, naming its scope from how many databases the pipeline was
// built over.
func (p *WhiffPipeline) recallPage(ctx context.Context, run *whiffRun, opts seam.RecallOptions) (seam.PalaceRecallPage, error) {
	if run.pinned != nil {
		return run.pinned.recallOnViews(ctx, run.set, p.databases, opts, run.vectors[opts.Query], run.profile)
	}
	if len(p.databases) == 1 {
		return p.recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{
			Database: p.databases[0], RecallOptions: opts})
	}
	return p.recall.RecallMany(ctx, seam.PalaceRecallManyRequest{
		Databases: p.databases, RecallOptions: opts})
}

// whiffRecallQuery is the text one segment asks recall for. Recall refuses a
// query longer than seam.PalaceRecallMaxQueryBytes rather than answer a
// different question than the one asked; the whiff asks on the person's
// behalf, so it asks what it can: the segment's leading text up to that limit,
// cut on a rune boundary, the rule the message owner uses to bound the prompt
// it hands the whiff. A long message still stirs memories from its opening.
func whiffRecallQuery(text string) string {
	if len(text) <= seam.PalaceRecallMaxQueryBytes {
		return text
	}
	cut := seam.PalaceRecallMaxQueryBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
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
