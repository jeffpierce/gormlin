package palace

// Provenance: ported from the earlier implementation (recallSingleWithClaims
// and recallV2, 2026-09-21).
// Named split of recall.go at a function boundary for the 300-line bound: this
// file holds stages 1 through 8 for one View, recall.go holds the service and
// the two entry points, and recall_options.go holds stage 0 and the pool
// predicate. All four carry the same divergence list; recall.go states it.
//
// Adaptation at the type seam: e.authorityClaims()/e.authorityAndGraphClaims()
// become GraphAndAuthorityClaims over View.EachEdge (recall_graph_stage_claims.go),
// so stage 2's exclusion and stage 7's authority stage read one claims snapshot
// and cannot see two different graphs; e.AllMemories() becomes View.EachMemory.
//
// divergences beyond recall.go's list:
//   - RunDegradedRetrieval and RunEmptyCohortRetrieval are not called. A
//     degraded call is exactly this pipeline with the dense arm absent, and
//     calling those helpers would rebuild the same BM25F and exact-anchor arms
//     a second time over the same pool. The marker is built from
//     recall_degraded.go's own exported constants, so the wire vocabulary a
//     consumer sees is byte-identical to the one those helpers produce.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallLocal is one database's stage state for one call. Everything in it is
// copied out of the View, so nothing is held past that View's Generation.
type recallLocal struct {
	database        string
	view            View
	pool            map[int64]Memory
	lexical         []BM25FCandidate
	anchor          []anchorMatch
	dense           DenseCandidateReport
	fused           []FusedCandidate
	gate            RelevanceGateResult
	accepted        []FusedCandidate
	authorityOut    RecallAuthorityOutput
	expanded        []RecallGraphExpandedItem
	graphBundle     *GraphPackedBundle
	corpus          *recallCorpus
	authorityClaims []ClassedSemanticEdge
	graphClaims     []ClassedSemanticEdge
	intent          AuthorityIntent
	searchMethod    string
	degradation     *DegradationMarker
	coverage        seam.PalaceRecallCoverage
	scanned         int
	excluded        int
}

// runLocalArms runs stages 1 through 4 for one View: acquire the claims
// snapshot, build the candidate pool under the derived exclusion, rebuild the
// corpus artifacts over exactly that pool, and run the three independent arms.
// It stops short of fusion so a multi-database call can fuse globally over
// every database's arm output rather than electing local winners.
func (s *RecallService) runLocalArms(ctx context.Context, op string, view View, normalized recallNormalized,
	vector []float32, profile seam.PalaceEmbeddingProfile) (recallLocal, error) {
	local := recallLocal{database: view.Database(), view: view, intent: normalized.Intent,
		searchMethod: recallSearchMethod(normalized.Query, vector)}
	gen := view.Generation()
	log := s.stageLog(op, local.database, gen)

	// Stages 1 through 3 do not read the query, so an operation asking several
	// queries of one Generation builds them once (recall_corpus.go).
	corpus, reused, err := s.recallCorpusFor(ctx, view, normalized, profile, log)
	if err != nil {
		return local, err
	}
	local.authorityClaims, local.graphClaims, local.corpus = corpus.authorityClaims, corpus.graphClaims, corpus
	local.pool, local.scanned, local.excluded = corpus.pool, corpus.scanned, corpus.excluded
	log.Debug("recall_artifacts", "pool", len(corpus.pool), "terms", corpus.stats.TotalDocuments(), "anchors", len(corpus.pool), "reused", reused)

	armLimit := recallArmLimit(normalized.Limit)
	local.lexical = BM25FCandidates(corpus.stats, local.pool, normalized.Query, armLimit)
	log.Debug("recall_arm", "arm", RetrievalArmBM25F, "candidates", len(local.lexical), "truncated", len(local.lexical) == armLimit)
	local.anchor = recallAnchorMatches(corpus.anchors, normalized.Query, local.pool)
	log.Debug("recall_arm", "arm", RetrievalArmExactAnchor, "names", len(local.anchor))

	cohort := recallCohort(profile)
	local.coverage = corpus.coverage
	local.degradation, err = s.denseArm(ctx, &local, cohort, vector, armLimit, log)
	if err != nil {
		return local, err
	}
	if local.degradation != nil {
		local.coverage.Degradation = &seam.PalaceRecallDegradation{Mode: local.degradation.Mode,
			Arms: append([]string(nil), local.degradation.Arms...)}
	}
	return local, nil
}

// denseArm runs stage 4's dense arm and decides the page's degradation marker.
// With no query vector the arm cannot run at all; with a vector but an empty
// compatible cohort it runs and honestly finds nothing, which is an incomplete
// index rather than proof that no relevant memory exists.
func (s *RecallService) denseArm(ctx context.Context, local *recallLocal, cohort VectorCohort,
	vector []float32, armLimit int, log *slog.Logger) (*DegradationMarker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(vector) == 0 {
		marker := DegradationMarker{Mode: RetrievalModeDegradedNoEmbedding,
			Arms: []string{RetrievalArmBM25F, RetrievalArmExactAnchor}}
		log.Debug("recall_degraded", "mode", marker.Mode, "arms", marker.Arms)
		return &marker, nil
	}
	if !local.coverage.CohortReady || local.coverage.Embedded == nil {
		marker := DegradationMarker{Mode: seam.PalaceRecallDegradedUnqualifiedCohort,
			Arms: []string{RetrievalArmBM25F, RetrievalArmExactAnchor}}
		// One WARN when a database's cohort turns incomplete; every query after
		// it (a whiff asks one per prompt segment) repeats at DEBUG.
		s.cohortIncomplete.Fail(log, slog.LevelWarn, local.database, "", "recall_degraded", "mode", marker.Mode, "cause", "incomplete_embedding_cohort")
		return &marker, nil
	}
	s.cohortIncomplete.Recover(log, local.database, "recall_recovered", "cause", "embedding_cohort_complete")
	cohortHits := *local.coverage.Embedded
	report, err := DenseCandidates(ctx, local.view, cohort, local.pool, vector, armLimit)
	if err != nil {
		level := slog.LevelWarn
		if ctx.Err() != nil {
			level = slog.LevelDebug // the caller stopped waiting; nothing failed
		}
		log.Log(ctx, level, "recall_arm", "arm", "dense", "outcome", "failed", "cause", "vector_scan_failed")
		return nil, err
	}
	local.dense = report
	log.Debug("recall_arm", "arm", "dense", "candidates", len(report.Candidates),
		"truncated", len(report.Candidates) == armLimit, "cohort_hits", cohortHits)
	if cohortHits == 0 {
		marker := DegradationMarker{Mode: RetrievalModeDegradedEmptyCohort,
			Arms: []string{RetrievalArmBM25F, RetrievalArmExactAnchor}}
		log.Debug("recall_degraded", "mode", marker.Mode, "arms", marker.Arms)
		return &marker, nil
	}
	return nil, nil
}

// excludedIDs consults the derived authority exclusion, and only under the
// current intent. The historical intent skips the projection entirely, which is
// what makes superseded documents searchable again. An absent implementation is
// logged rather than reported as an exclusion that found nothing.
func (s *RecallService) excludedIDs(ctx context.Context, database string, intent AuthorityIntent,
	claims []ClassedSemanticEdge, log *slog.Logger) (map[int64]struct{}, error) {
	if intent != AuthorityIntentCurrent {
		return nil, nil
	}
	if s.exclusion == nil {
		log.Warn("recall_pool", "excluded_authority", 0, "cause", "authority_exclusion_unwired")
		return nil, nil
	}
	return s.exclusion.ExcludedMemoryIDs(ctx, database, claims)
}

// runLocal is the single-database composition: stages 1 through 8 in order.
func (s *RecallService) runLocal(ctx context.Context, op string, view View, normalized recallNormalized,
	vector []float32, profile seam.PalaceEmbeddingProfile) (recallLocal, error) {
	cohort := recallCohort(profile)
	local, err := s.runLocalArms(ctx, op, view, normalized, vector, profile)
	if err != nil {
		return local, err
	}
	log := s.stageLog(op, local.database, view.Generation())

	local.fused = FuseRRF(FusionArms{Lexical: local.lexical, Anchor: rankAnchorMatches(local.anchor, recallArmLimit(normalized.Limit), poolCreated(local.pool)), Dense: local.dense})
	log.Debug("recall_fuse", "k", RRFK, "fused", len(local.fused), "top_rank", recallTopRank(local.fused))

	local.gate = GateFusedCandidates(local.fused)
	recordRecallGate(diag.UnitFrom(ctx), local.gate)
	local.accepted = local.gate.Candidates
	if len(local.accepted) > normalized.Limit {
		local.accepted = local.accepted[:normalized.Limit]
	}

	if err := s.applyAuthority(ctx, &local, log); err != nil {
		return local, err
	}
	s.applyExpansion(ctx, &local, normalized, cohort, vector, log)
	return local, nil
}

// applyAuthority is stage 7. A nil stage is the contract's own
// no-authored-claims behaviour: the gated set, byte-identical.
func (s *RecallService) applyAuthority(ctx context.Context, local *recallLocal, log *slog.Logger) error {
	if s.authority == nil {
		log.Warn("recall_authority", "collapsed", 0, "heads", 0, "amendments", 0, "conflicts", 0,
			"receipts", 0, "cause", "authority_stage_unwired")
		local.authorityOut = RecallAuthorityOutput{Results: local.accepted}
		return nil
	}
	out, err := s.authority.ApplyRecallAuthority(ctx, RecallAuthorityInput{Database: local.database,
		Intent: local.intent, Claims: local.authorityClaims, Results: local.accepted, Pool: local.pool})
	if err != nil {
		return err
	}
	if out.Results == nil {
		out.Results = local.accepted
	}
	local.authorityOut = out
	local.accepted = out.Results
	log.Debug("recall_authority", "collapsed", out.Collapsed, "heads", out.Heads, "amendments", out.Amendments,
		"conflicts", out.Conflicts, "receipts", out.Receipts, "warning", out.Warning)
	return nil
}

// applyExpansion is stage 8, kill-gated off by default and strictly additive:
// any walk, receipt or packing failure leaves the flat-plus-authority prefix
// unchanged, which is exactly what ApplyGraphStage returning no items means.
func (s *RecallService) applyExpansion(ctx context.Context, local *recallLocal, normalized recallNormalized,
	cohort VectorCohort, vector []float32, log *slog.Logger) {
	if !normalized.Opts.GraphExpand {
		return
	}
	if normalized.IntentWarning != "" {
		local.graphBundle = failedGraphExpansion("unrecognized_authority_intent")
		log.Warn("recall_graph", "cause", "unrecognized_authority_intent", "effect", "graph expansion skipped")
		return
	}
	// Stored rows of every walkable class plus the similarity projection's
	// derived "similar" edges, current at this View (Option C).
	derived := similarityDerivedFor(ctx, s.source, local.view)
	// The claims, their scope and their grouping by node are the corpus's, built
	// once per saved state (graph_walk_index.go), as are its statistics and anchors.
	index := local.corpus.walkIndex(local.view, local.database, derived, normalized.Filter.Archive == seam.PalaceRecallArchiveActive)
	skippedArchived, counts := index.skippedArchived, index.counts()
	expanded, bundle := ApplyGraphStage(ctx, local.view, local.database, local.pool, local.accepted,
		local.intent, local.authorityClaims, index.adjacency, normalized.Opts, cohort, vector,
		local.corpus.stats, local.corpus.anchors, s.log)
	local.expanded, local.graphBundle = expanded, bundle
	packed, tokens := 0, 0
	if bundle != nil {
		packed, tokens = len(bundle.Items), bundle.UsedTokens
		bundle.EdgeClassCounts, bundle.SimilarityState, bundle.SkippedArchived = counts, derived.state, skippedArchived
	}
	log.Debug("recall_graph", "seeds", len(local.accepted), "admitted", len(expanded), "packed", packed, "tokens", tokens,
		"edge_class_counts", counts, "similarity_state", derived.state, "skipped_archived", skippedArchived)
}

func recallTopRank(fused []FusedCandidate) int {
	if len(fused) == 0 {
		return 0
	}
	return fused[0].Rank
}

// stageLog binds the fields every recall line carries: the sub-module, the
// operation ID, the database, and the Generation sequence with a digest prefix.
// Query text, subjects, content, keywords, vectors and credential material
// never reach it.
func (s *RecallService) stageLog(op, database string, gen Generation) *slog.Logger {
	return s.log.With("module", string(seam.ModulePalaceRecall), "op", op, "db", database,
		"gen_seq", gen.Sequence, "gen_digest", projectionDigestPrefix(gen.Digest))
}
