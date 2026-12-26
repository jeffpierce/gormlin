package palace

// Provenance: ported from the earlier implementation (the recallSingleWithClaims
// composition and RecallMany, 2026-09-21). This is the join's
// service and its two entry points. The named splits for the 300-line bound,
// each at a function boundary, are: recall_options.go (stage 0 admission and
// the stage-2 pool predicate), recall_stages.go (stages 1 through 8 for one
// View), recall_page.go (stage 9 and the single-database page shaping),
// recall_page_many.go (the cross-database global merge) and recall_pinned.go
// (the stages over Views the caller already holds, which both entry points
// below end in). recall_test.go is the targeted regression support.
//
// Adaptation at the type seam: Engine becomes View, the DBManager's []*Engine
// becomes a ViewSet of explicitly named databases, and no View, ViewSet or
// Generation leaves internal/palace — PalaceRecallGeneration is the seam's own
// serializable stamp. Stage order is the contract's and runs exactly once per
// call. Recall is FreshnessCurrent only: every call acquires the
// View it computes against and shapes its page from that same View inside the
// one call, and there is no stamped read.
//
// divergences:
//   - bumpAccessStats is removed entirely, not ported: AccessCount and
//     LastAccessed are durable memory fields and a projection never writes.
//     seam.RecallOptions therefore has no ReadOnly field to honour, and no
//     recall or audit read moves either value. Access tracking is a v1.1 Store
//     command owned by authority maintenance.
//   - the legacy-scorer dispatch and RawSimilarity are not ported: Gormlin has no
//     legacy scorer to roll back to, so ScorerVersionRecallV2 is the one value
//     this pipeline can produce.
//   - stage 7 (authority) and the stage-2 derived exclusion are reached through
//     the two interfaces declared below rather than through
//     e.applyAuthorityStage / NewAuthorityExclusionProjectionFromClassed.
//     authority maintenance owns that stage and had
//     not landed when this join was written; an interface the join owns is an
//     honest seam, where a guessed concrete signature would have been an
//     invented implementation. A nil stage is the contract's own
//     no-authored-claims behaviour: the gated set, byte-identical.
//   - stage 8 is reached through ApplyGraphStage (recall_graph_stage.go), which
//     is itself blocked on the crosslink and authority-maintenance leaves; this
//     file adds no new undefined symbol of its own.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecallQueryEmbedder is stage 0's embedding capture: one query embedding per
// call, read at operation start and never invented by a View. An
// implementation that cannot embed returns the pinned profile it did manage to
// read together with the error, so a degraded page can still name the profile
// it would have scanned. Its method is unexported-shaped on purpose only in
// spirit: the interface is small so a test can supply a deterministic vector
// without reaching the network.
type RecallQueryEmbedder interface {
	EmbedRecallQuery(ctx context.Context, text string) ([]float32, seam.PalaceEmbeddingProfile, error)
}

type storeRecallEmbedder struct{ store *Store }

// NewStoreRecallEmbedder adapts the Store's configured embedding path to
// RecallQueryEmbedder. It is declared here rather than on the Store because
// store.go is the Store owner's file; this adapter adds no Store method.
func NewStoreRecallEmbedder(store *Store) RecallQueryEmbedder {
	return storeRecallEmbedder{store: store}
}

func (e storeRecallEmbedder) EmbedRecallQuery(ctx context.Context, text string) ([]float32, seam.PalaceEmbeddingProfile, error) {
	if e.store == nil {
		return nil, seam.PalaceEmbeddingProfile{}, projectionUnavailable("The Palace recall service has no store to embed with.", CauseProjectionUnavailable)
	}
	return e.store.generateEmbedding(ctx, text)
}

// RecallAuthorityExclusion is the stage-2 derived exclusion, owned by
// authority maintenance. It is consulted only under authority
// intent current; the historical intent skips it entirely, which is exactly
// what makes superseded documents searchable again. A nil implementation
// excludes nothing and is logged as such.
type RecallAuthorityExclusion interface {
	ExcludedMemoryIDs(ctx context.Context, database string, claims []ClassedSemanticEdge) (map[int64]struct{}, error)
}

// RecallAuthorityInput is what stage 7 is handed: the gated, limit-truncated
// prefix in its final order, the same claims snapshot stage 2 read, and the
// pool the arms ran over.
type RecallAuthorityInput struct {
	Database string
	Intent   AuthorityIntent
	Claims   []ClassedSemanticEdge
	Results  []FusedCandidate
	Pool     map[int64]Memory
}

// RecallAuthorityOutput is what stage 7 returns. Results may collapse
// duplicates and resolve supersession heads but changes no score and no order
// of what survives; Bundles carries the amendment and contradiction bundles for
// the seam's opaque per-item AuthorityBundle slot. A duplicate fork or cycle
// sets Warning and returns the uncollapsed set, never an empty recall.
type RecallAuthorityOutput struct {
	Results    []FusedCandidate
	Bundles    map[int64][]byte
	Collapsed  int
	Heads      int
	Amendments int
	Conflicts  int
	Receipts   int
	Warning    string
}

// RecallAuthorityStage is stage 7, post-gate and pre-output, over the same
// claims snapshot stage 2 read.
type RecallAuthorityStage interface {
	ApplyRecallAuthority(ctx context.Context, in RecallAuthorityInput) (RecallAuthorityOutput, error)
}

// RecallService implements seam.PalaceRecallService by composing this leaf's
// pure stages over the projection seam. Recall is FreshnessCurrent only. The
// one derived state it keeps between calls is the recall corpus per database
// and selection, shared by whiffs and explicit recalls, keyed by the exact
// Generation it was built from, replaced by a newer one and bounded in slots
// and bytes (recall_corpus_shared.go, recall_corpus_budget.go).
type RecallService struct {
	source    ProjectionSource
	embed     RecallQueryEmbedder
	authority RecallAuthorityStage
	exclusion RecallAuthorityExclusion
	coverage  *IndexCoverage
	log       *slog.Logger

	embedFailing     diag.Transition // the failing episode from the first failed query embedding until one succeeds
	cohortIncomplete diag.Transition // per database: from an incomplete embedding cohort until a complete one

	corpora recallCorpusShared // retained corpora (whiff and explicit), latest Generation per database and selection
	// deltaFloor replaces recallCorpusDeltaFloor when set (tests reach the
	// rebuild fallbacks with small databases).
	deltaFloor int
}

var _ seam.PalaceRecallService = (*RecallService)(nil)

// NewRecallService returns the recall pipeline over source. embed may be nil,
// which makes every call take the contract's degraded_no_embedding path rather
// than fail. authority and exclusion may be nil until
// authority maintenance is wired; both absences are logged on every call so an operator never reads a stage that did not run as a stage that
// found nothing.
func NewRecallService(source ProjectionSource, embed RecallQueryEmbedder, authority RecallAuthorityStage,
	exclusion RecallAuthorityExclusion, log *slog.Logger) *RecallService {
	if log == nil {
		log = slog.Default()
	}
	return &RecallService{source: source, embed: embed, authority: authority,
		exclusion: exclusion, coverage: NewIndexCoverage(log), log: log}
}

// ProjectionName is the projection name assigned to this pipeline.
func (s *RecallService) ProjectionName() string { return recallProjectionName }

// Footprint reports what is retained for database: its recall corpora (whiff
// and explicit), or empty.
func (s *RecallService) Footprint(database string) ProjectionFootprint {
	return s.corpora.footprint(database)
}

// RecallSingle is the single-database call, scope database_local_single_call.
func (s *RecallService) RecallSingle(ctx context.Context, in seam.PalaceRecallSingleRequest) (page seam.PalaceRecallPage, err error) {
	op := string(seam.NewOpaqueID())
	ctx, unit := s.startRecallUnit(ctx, op, "single")
	defer unit.End(&err)
	normalized, err := recallNormalize(in.RecallOptions)
	if err != nil {
		recallDone(unit, in.Database, 0, "", "", "refused", "recall_admission_refused")
		return seam.PalaceRecallPage{}, err
	}
	s.logRecallLimitClamp(op, in.Database, normalized)
	recordRecallAdmission(unit, normalized, 1)
	if !validName(in.Database) {
		recallDone(unit, in.Database, 0, "", "", "refused", "recall_database_invalid")
		return seam.PalaceRecallPage{}, projectionRefused("A recall request must name a valid database.", "recall_database_invalid")
	}
	if s.source == nil {
		recallDone(unit, in.Database, 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, projectionUnavailable("The Palace recall service has no projection source.", CauseProjectionUnavailable)
	}
	vector, profile := s.embedQuery(ctx, normalized, "op", op, "db", in.Database)
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(unit, in.Database, err)
	}

	view, err := s.source.AcquireView(ctx, in.Database)
	if err != nil {
		recallDone(unit, in.Database, 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, err
	}
	defer view.Release()
	recordRecallView(unit, view)
	page, err = s.singleOnView(ctx, op, unit, view, normalized, vector, profile)
	if err == nil {
		page.LimitAdjustment = recallLimitAdjustment(normalized)
	}
	return page, err
}

// RecallMany is the multi-database call, scope database_global_multi_call. The
// ViewSet is acquired all-or-nothing and every member Generation is pinned for
// the whole call, so the page carries every Generation it was computed from.
// Local winners are never elected: each database's arm candidates enter one
// global fusion before the gate runs.
func (s *RecallService) RecallMany(ctx context.Context, in seam.PalaceRecallManyRequest) (page seam.PalaceRecallPage, err error) {
	op := string(seam.NewOpaqueID())
	ctx, unit := s.startRecallUnit(ctx, op, "many")
	defer unit.End(&err)
	normalized, err := recallNormalize(in.RecallOptions)
	if err != nil {
		recallDone(unit, "", 0, "", "", "refused", "recall_admission_refused")
		return seam.PalaceRecallPage{}, err
	}
	s.logRecallLimitClamp(op, "", normalized)
	databases, err := recallNormalizeDatabases(in.Databases)
	if err != nil {
		recallDone(unit, "", 0, "", "", "refused", "recall_databases_refused")
		return seam.PalaceRecallPage{}, err
	}
	recordRecallAdmission(unit, normalized, len(databases))
	if s.source == nil {
		recallDone(unit, "", 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, projectionUnavailable("The Palace recall service has no projection source.", CauseProjectionUnavailable)
	}
	vector, profile := s.embedQuery(ctx, normalized, "op", op, "db", "", "databases", databases)
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(unit, "", err)
	}

	views, err := s.source.AcquireViews(ctx, databases)
	if err != nil {
		recallDone(unit, "", 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, err
	}
	defer views.Release()
	recordRecallViews(unit, views)
	page, err = s.manyOnViews(ctx, op, unit, views, databases, normalized, vector, profile)
	if err == nil {
		page.LimitAdjustment = recallLimitAdjustment(normalized)
	}
	return page, err
}

func (s *RecallService) logRecallLimitClamp(operationID, database string, normalized recallNormalized) {
	if normalized.LimitClamped && s.log != nil {
		s.log.Info("palace recall limit clamped", "module", string(seam.ModulePalaceRecall),
			"operation_id", operationID, "database", database, "decision_point", "recall_limit",
			"requested_limit", normalized.RequestedLimit, "applied_limit", normalized.Limit,
			"cause", "recall_limit_out_of_range", "effect", "recall continues", "receipt", true)
	}
}

// embedQuery is stage 0's embedding capture. An embedding failure is not an
// error path: the dense arm simply cannot run, and the page carries the
// degraded marker recall_page.go attaches. correlation names the call (its
// op and database) on the transition records, with the recall unit's trace
// and unit ids: at the default floor the degradation warning can be the only
// record of the call that is written, so it has to say which call it was.
func (s *RecallService) embedQuery(ctx context.Context, normalized recallNormalized, correlation ...any) ([]float32, seam.PalaceEmbeddingProfile) {
	unit := diag.UnitFrom(ctx)
	correlation = append(correlation, "trace_id", unit.TraceID(), "unit_id", unit.UnitID())
	if s.embed == nil {
		recordQueryEmbedding(unit, "not_configured", seam.PalaceEmbeddingProfile{}, nil)
		return nil, seam.PalaceEmbeddingProfile{}
	}
	vector, profile, err := s.embed.EmbedRecallQuery(ctx, normalized.Query)
	err, cause := validateRecallQueryEmbedding(vector, profile, err)
	if err != nil {
		recordQueryEmbedding(unit, cause, profile, err)
		// Warn once on the transition to failing; repeats are per-request detail.
		s.embedFailing.Fail(s.log, slog.LevelWarn, "embed", embedEpisode(err), "recall_degraded", append(append([]any{"module", string(seam.ModulePalaceRecall)},
			correlation...), append([]any{"mode", RetrievalModeDegradedNoEmbedding, "arms", []string{RetrievalArmBM25F, RetrievalArmExactAnchor},
			"effect", "recall is keyword-only until embeddings return", "cause", cause,
			"profile_revision", profile.ConfigRevision, "profile_model", profile.Model}, embedErrorAttrs(err)...)...)...)
		return nil, profile
	}
	recordQueryEmbedding(unit, "embedded", profile, nil)
	s.embedFailing.Recover(s.log, "embed", "recall_recovered", append(append([]any{"module", string(seam.ModulePalaceRecall)},
		correlation...), "mode", "hybrid", "cause", "embedding_available")...)
	return vector, profile
}

// recallCohort builds the vector cohort from the pinned profile. A View never
// invents one: configuration is not snapshot state.
func recallCohort(profile seam.PalaceEmbeddingProfile) VectorCohort {
	return VectorCohort{Model: profile.Model, InputScheme: profile.InputScheme, Dimensions: profile.Dimensions}
}
