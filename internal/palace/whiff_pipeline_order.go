// ported from the earlier implementation's whiff_pipeline.go
// ported 2026-09-21
// Named split of whiff_pipeline.go at a function boundary for the
// 300-line file limit: this file carries THE ORDER and Run, the only pass that knows
// which stage runs before which. whiff_pipeline.go carries the type and its
// construction, whiff_pipeline_run.go one run's state and the ordered candidate
// gates, and whiff_pipeline_gather.go step 4's retrieval. Same header, same seam
// adaptation and same divergences: see whiff_pipeline.go.
//
// ★ THE ORDER, AND WHY EACH POSITION IS THE ONE IT IS.
//
//  1. PROMPT ELIGIBILITY (whiff_eligibility.go). First, because it is the only
//     gate that can decline the whole turn, and it costs one string walk. A
//     greeting, a control turn or a tool-result envelope buys nothing and must
//     not buy a segmentation embed either.
//
//  2. SEGMENTATION (whiff_segmentation.go). One batched embed call for the
//     whole prompt, never a blob. Anchors survive a dead embedder; prose does
//     not, and is dropped rather than guessed at.
//
//  3. CONTEXT REDUNDANCY ON THE QUERY (whiff_redundancy.go). Still before
//     retrieval. A prose segment the model can already see in its live context
//     would retrieve what the model already has, so it is not retrieved at all.
//     ANCHORS ARE DELIBERATELY EXEMPT from this pre-retrieval pass: an
//     identifier in the prompt is almost always echoed in the context around
//     it, and suppressing the anchor because its own text is visible would kill
//     the one qualification path that is independent of embedding score. The
//     gate still rules on anchor-derived CANDIDATES at step 5 — there the
//     question is whether the ANSWER is already in context, which is the
//     question the stage was written to answer.
//
//  4. RETRIEVAL (recall). The cost steps 1-3 exist to avoid paying. The run
//     takes one ViewSet and embeds every surviving segment's query in one
//     batch, then makes one recall call per segment over the named databases
//     against that one set (whiff_pipeline_gather.go's prepare). A slow
//     embedding or a slow retrieval is waited for, and only the caller's own
//     cancellation ends the run (whiff_pipeline_budget.go). Every candidate
//     below has already cleared recall's own
//     relevance gate, by EITHER of that gate's arms. The value the later
//     score-reading stages weigh is the gate-normalised score of the arm that
//     admitted the candidate — the raw cosine for the dense arm, the BM25F score
//     over its own floor for the lexical arm — and never the page's rank-fusion
//     artifact; see whiff_arm_evidence.go for the evidence and the arm naming.
//
//  5. CANDIDATE GATES, per segment, in this order: degraded (when the run is
//     degraded) -> exact-anchor rescue / score floor -> context redundancy ->
//     authority -> ambiguous margin -> habituation. Cheap local admission first
//     so an unqualified candidate never reaches a gate that costs a graph
//     snapshot or an embed. AUTHORITY RESOLVES BEFORE PACKING: a
//     superseded or duplicate record must be settled while the cohort
//     that explains it is still intact.
//
//  6. PACK (whiff_token_pack.go). Last, always, under the run's hit cap
//     (whiff_hit_budget.go chose what fits it). Truncation is announced.
//
// ★ FAIL CLOSED, AND EXPLICABLE. Evaluation stops at a candidate's first
// suppression — later gates did not run and are not represented as if they had,
// which is the rule whiff_shadow.go already follows. Every suppression appends
// its stage's own WhiffDecision, so a silent whiff can always be read back to
// the gate that produced the silence. Silence is a correct and frequent result.
//
// ★ WHY NOT WhiffShadowRecorder. The shadow recorder applies ONE flat stage
// list to ONE flat candidate list. Two of the landed stages are cohort-scoped —
// the margin gate snapshots a candidate set's top two scores, and the authority
// stage is database-local by construction (whiff_authority.go) — so they must be
// rebuilt per segment and per database, while the hit quota is global across all
// of them. A flat observer cannot express that, so the recorder stays what it
// is: the observer for already-gathered eval fixtures.
package palace

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Run performs one involuntary-recall pass and returns the observation: the
// model-facing WhiffPayload plus every stage decision that produced it.
//
// prompt is the arriving turn. modelContext is what the model can ALREADY see —
// the conversation so far, WITHOUT this turn. Passing the prompt back in as part
// of the context would make the turn redundant with itself.
//
// An empty Payload.Hits is a normal, frequent, correct result, and it is always
// explicable: read Decisions in order, or PromptSegments and Considered when the
// prompt produced no query or retrieval produced no candidate.
func (p *WhiffPipeline) Run(ctx context.Context, prompt, modelContext string) WhiffObservation {
	observation := WhiffObservation{
		Decisions: make([]WhiffDecision, 0),
		Payload:   WhiffPayload{Hits: make([]WhiffRenderedHit, 0)},
	}
	if p == nil {
		observation.Degraded, observation.DegradedCause = true, "pipeline_unavailable"
		return observation
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, unit := diag.StartUnit(ctx, p.log, diag.UnitSpec{Kind: whiffUnitKind, Module: seam.ModulePalaceToolFace})
	defer unit.End(nil)
	// No deadline of the run's own: the automatic whiff waits for its embedding
	// and its retrieval (whiff_pipeline_budget.go). Only the caller's own
	// cancellation ends a run early, and the run's one INFO line is written
	// whichever way Run returns.
	report := &whiffReport{started: time.Now(), outcome: "completed", views: "none"}
	p.claimOutageOwner(report)
	defer p.logWhiffDone(unit, &observation, report)
	if whiffCancelled(ctx, &observation, report) {
		return observation
	}

	// GATE 1 — prompt eligibility, before any retrieval or embedding cost.
	eligibility := NewPromptEligibilityStage(prompt).Evaluate(nil)
	observation.Decisions = append(observation.Decisions, eligibility)
	if !eligibility.Admit {
		report.outcome = "ineligible"
		unit.Set("ineligible", string(eligibility.Reason))
		return observation
	}
	// Segmenter and recall share only this eligible lookup's exact-input cache,
	// and every segment's recall shares one corpus build per Generation. Both
	// are created after prompt admission and expire with this Run.
	ctx = withRecallCorpusCache(withWhiffEmbeddingCache(ctx))

	// STEP 2 — segmentation. One batched embed call, never a blob; the
	// prompt's anchors ride on it so their query vectors cost no second call.
	segmenter, anchorBatch := p.runSegmenter(prompt)
	segmentStarted := time.Now()
	segmentation := segmenter.Segment(ctx, prompt)
	report.observeStage(whiffStageSegmentation, time.Since(segmentStarted))
	observation.PromptSegments = len(segmentation.Segments)
	report.mark(&report.segmentedAt, &report.reached.segmented)
	if whiffCancelled(ctx, &observation, report) {
		return observation
	}
	if segmentation.Degraded {
		observation.Degraded = true
		observation.DegradedCause = "segmentation_degraded"
		observation.Decisions = append(observation.Decisions, WhiffDecision{
			Stage:   whiffSegmentationStageName,
			Reason:  segmentation.Reason,
			Applied: WhiffAdmissionThreshold(),
		})
		report.fail("segmentation_degraded", "", -1)
		p.segmentationOutage(ctx, report, segmentation.embeddingErr)
	}
	if len(segmentation.Segments) == 0 {
		report.outcome = "no_query"
		return observation
	}

	run := p.newRun(ctx, &observation, modelContext, prompt)
	run.report = report
	defer run.release()

	// GATE 3 — context redundancy on the QUERY. Still before retrieval; see the
	// file header for why anchors are exempt from this pass and not from the
	// candidate pass at step 5.
	queries := make([]WhiffSegment, 0, len(segmentation.Segments))
	for _, segment := range segmentation.Segments {
		if segment.Kind == WhiffSegmentProse {
			probe := WhiffCandidate{
				Subject:      segment.Text,
				Body:         segment.Text,
				SegmentIndex: segment.Index,
			}
			if decision := run.redundancy.Evaluate(&probe); !decision.Admit {
				observation.Decisions = append(observation.Decisions, decision)
				continue
			}
		}
		queries = append(queries, segment)
	}
	if len(queries) == 0 {
		report.outcome = "no_query"
		observation.Decisions = run.appendCandidateDecisions(observation.Decisions)
		return observation
	}

	// STEPS 4 AND 5 — retrieval, then the candidate gates, per segment. The
	// run's Views and every query vector are prepared once, then each segment
	// is retrieved and ruled on in turn until the segments end or the caller
	// cancels.
	run.weights = whiffSegmentWeights(queries)
	p.prepare(run, queries, anchorBatch)
	report.mark(&report.preparedAt, &report.reached.prepared)
	survivors := make([]WhiffCandidate, 0, WhiffMaxHits)
	admitted := make(map[whiffCandidateKey]struct{}, WhiffMaxHits)
	for _, segment := range queries {
		if run.stopped() {
			break
		}
		cohort, complete := p.gather(run, segment)
		if !complete {
			if run.stopped() {
				break
			}
			continue
		}
		report.retrieved++
		// Considered counts what retrieval produced, which is not the same as
		// what was ruled on: a memory a later segment reaches again was
		// considered again but is not re-evaluated (see the dedupe below).
		observation.Considered += len(cohort)
		if len(cohort) == 0 {
			continue
		}

		// Both gates below are cohort-scoped and are therefore rebuilt for every
		// segment: the margin gate snapshots THIS query's top two scores, and
		// the authority stage is database-local, so one is built per database
		// represented in this cohort.
		margin := NewWhiffMarginStage(cohort)
		authority := run.authorityStages(cohort)

		for i := range cohort {
			candidate := &cohort[i]
			key := whiffCandidateKey{database: candidate.Database, memoryID: candidate.MemoryID}
			if _, already := admitted[key]; already {
				// One memory is ONE candidate however many segments reached it.
				// Re-evaluating it would spend a second quota slot on the same
				// pointer and write a second receipt for a decision already
				// taken.
				continue
			}
			if !run.evaluate(candidate, margin, authority[candidate.Database]) {
				continue
			}
			admitted[key] = struct{}{}
			survivors = append(survivors, *candidate)
		}
	}
	if ctx.Err() != nil {
		// A cancelled caller is not answered; nothing is packed for a person
		// who stopped waiting.
		whiffCancelled(ctx, &observation, report)
		observation.Decisions = run.appendCandidateDecisions(observation.Decisions)
		return observation
	}

	// STEP 6 — the pack, last, and the only enforcer of the run's hit cap
	// (whiff_hit_budget.go decides the cap and what fits it).
	//
	// The receipts and the rendering come from two fresh instances of the same
	// landed stage over the same slice in the same order, so they cannot
	// disagree: NewWhiffPackStage is a per-stream counter with no other state.
	// Deriving one from the other would mean a third implementation of the quota
	// rule, which is exactly what the pack leaf exists to prevent.
	// Ranked once across every segment and database, cited neighbours pulled
	// in, caller-habituated and over-budget secondary hits dropped
	// (whiff_pipeline_finalize.go).
	run.settleDatabases()
	report.mark(&report.finalizeAt, &report.reached.finalized)
	survivors = p.finalize(run, survivors)
	limit := run.budget.hits.MaxHits
	pack := &WhiffPackStage{limit: limit}
	for i := range survivors {
		run.record(pack.Evaluate(&survivors[i]))
	}
	observation.Payload = packWhiffPayloadLimit(survivors, limit)
	// What the hit budget cut is announced as truncation, like the pack's own.
	if cut := run.budget.hits.DroppedOverQuota + run.budget.hits.DroppedExtraBudget + run.budget.hits.DroppedPullInBudget; cut > 0 {
		observation.Payload.Truncated = true
		observation.Payload.TruncatedCount += cut
	}
	p.recordWhiffBudget(unit, run, &observation)
	observation.Decisions = run.appendCandidateDecisions(observation.Decisions)
	observation.StageMillis = whiffStageMillis(report)
	return observation
}
