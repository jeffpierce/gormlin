package palace

// Provenance: ported from the earlier implementation (the recallSingleWithClaims
// composition and RecallMany, 2026-09-21). This is the join's
// service and its two entry points. The named splits for the 300-line bound,
// each at a function boundary, are: recall_options.go (stage 0 admission and
// the stage-2 pool predicate), recall_stages.go (stages 1 through 8 for one
// View), recall_page.go (stage 9 and the single-database page shaping) and
// recall_page_many.go (the cross-database global merge). recall_test.go is the
// targeted regression support for all five.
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
	"fmt"
	"log/slog"
	"time"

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
// pure stages over the projection seam. It holds no derived state between
// calls: recall is FreshnessCurrent only, so there is nothing to stamp, nothing
// to discard and nothing retained past a Generation.
type RecallService struct {
	source    ProjectionSource
	embed     RecallQueryEmbedder
	authority RecallAuthorityStage
	exclusion RecallAuthorityExclusion
	coverage  *IndexCoverage
	log       *slog.Logger

	embedFailing diag.Transition // the failing episode from the first failed query embedding until one succeeds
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

// Footprint reports honestly that nothing is retained: every artifact this
// pipeline builds lives for the one call that built it.
func (s *RecallService) Footprint(database string) ProjectionFootprint {
	return ProjectionFootprint{ProjectionName: recallProjectionName, State: ProjectionEmpty}
}

// RecallSingle is the single-database call, scope database_local_single_call.
func (s *RecallService) RecallSingle(ctx context.Context, in seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	op := string(seam.NewOpaqueID())
	started := time.Now()
	normalized, err := recallNormalize(in.RecallOptions)
	if err != nil {
		s.doneLog(op, in.Database, started, 0, "", "", "refused", "recall_admission_refused")
		return seam.PalaceRecallPage{}, err
	}
	if !validName(in.Database) {
		s.doneLog(op, in.Database, started, 0, "", "", "refused", "recall_database_invalid")
		return seam.PalaceRecallPage{}, projectionRefused("A recall request must name a valid database.", "recall_database_invalid")
	}
	if s.source == nil {
		return seam.PalaceRecallPage{}, projectionUnavailable("The Palace recall service has no projection source.", CauseProjectionUnavailable)
	}
	vector, profile := s.embedQuery(ctx, op, in.Database, normalized)
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(op, in.Database, started, err)
	}

	view, err := s.source.AcquireView(ctx, in.Database)
	if err != nil {
		s.doneLog(op, in.Database, started, 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, err
	}
	defer view.Release()

	local, err := s.runLocal(ctx, op, view, normalized, vector, profile)
	if err != nil {
		s.doneLog(op, in.Database, started, 0, local.searchMethod, "", "failed", "recall_stage_failed")
		return seam.PalaceRecallPage{}, err
	}
	page, err := s.singlePage(ctx, view, normalized, local, profile)
	if err != nil {
		return s.recallPageFailure(op, in.Database, started, err)
	}
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(op, in.Database, started, err)
	}
	s.doneLog(op, in.Database, started, page.Count, page.SearchMethod, string(page.GateReasonCode), "completed", "")
	return page, nil
}

// RecallMany is the multi-database call, scope database_global_multi_call. The
// ViewSet is acquired all-or-nothing and every member Generation is pinned for
// the whole call, so the page carries every Generation it was computed from.
// Local winners are never elected: each database's arm candidates enter one
// global fusion before the gate runs.
func (s *RecallService) RecallMany(ctx context.Context, in seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	op := string(seam.NewOpaqueID())
	started := time.Now()
	normalized, err := recallNormalize(in.RecallOptions)
	if err != nil {
		s.doneLog(op, "", started, 0, "", "", "refused", "recall_admission_refused")
		return seam.PalaceRecallPage{}, err
	}
	databases, err := recallNormalizeDatabases(in.Databases)
	if err != nil {
		s.doneLog(op, "", started, 0, "", "", "refused", "recall_databases_refused")
		return seam.PalaceRecallPage{}, err
	}
	if s.source == nil {
		return seam.PalaceRecallPage{}, projectionUnavailable("The Palace recall service has no projection source.", CauseProjectionUnavailable)
	}
	vector, profile := s.embedQuery(ctx, op, "", normalized)
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(op, "", started, err)
	}

	views, err := s.source.AcquireViews(ctx, databases)
	if err != nil {
		s.doneLog(op, "", started, 0, "", "", "failed", CauseProjectionUnavailable)
		return seam.PalaceRecallPage{}, err
	}
	defer views.Release()

	locals := make([]recallLocal, 0, len(databases))
	for _, database := range databases {
		view, ok := views.View(database)
		if !ok {
			s.doneLog(op, database, started, 0, "", "", "failed", CauseProjectionUnavailable)
			return seam.PalaceRecallPage{}, projectionUnavailable("A named Palace database is not in the acquired view set.", CauseProjectionUnavailable)
		}
		local, localErr := s.runLocalArms(ctx, op, view, normalized, vector, profile)
		if localErr != nil {
			s.doneLog(op, database, started, 0, "", "", "failed", "recall_stage_failed")
			return seam.PalaceRecallPage{}, localErr
		}
		locals = append(locals, local)
	}
	page, err := s.manyPage(ctx, op, views, normalized, locals, vector, profile)
	if err != nil {
		return s.recallPageFailure(op, "", started, err)
	}
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(op, "", started, err)
	}
	s.doneLog(op, "", started, page.Count, page.SearchMethod, string(page.GateReasonCode), "completed", "")
	return page, nil
}

// embedQuery is stage 0's embedding capture. An embedding failure is not an
// error path: the dense arm simply cannot run, and the page carries the
// degraded marker recall_page.go attaches.
func (s *RecallService) embedQuery(ctx context.Context, op, database string, normalized recallNormalized) ([]float32, seam.PalaceEmbeddingProfile) {
	s.log.Debug("recall_admit", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
		"limit", normalized.Limit, "archive", normalized.Filter.Archive, "intent", normalized.Intent, "text_bytes", len(normalized.Query))
	if normalized.IntentWarning != "" {
		s.log.Warn("recall intent defaulted", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
			"cause", "unrecognized_authority_intent", "effect", "current recall used")
	}
	if s.embed == nil {
		return nil, seam.PalaceEmbeddingProfile{}
	}
	vector, profile, err := s.embed.EmbedRecallQuery(ctx, normalized.Query)
	err, cause := validateRecallQueryEmbedding(vector, profile, err)
	if err != nil {
		// Warn once on the transition to failing; repeats are per-request detail.
		s.embedFailing.Fail(s.log, slog.LevelWarn, "embed", "", "recall_degraded", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
			"mode", RetrievalModeDegradedNoEmbedding, "arms", []string{RetrievalArmBM25F, RetrievalArmExactAnchor},
			"effect", "recall is keyword-only until embeddings return", "cause", cause, "error_type", fmt.Sprintf("%T", err),
			"profile_revision", profile.ConfigRevision, "profile_model", profile.Model)
		return nil, profile
	}
	s.embedFailing.Recover(s.log, "embed", "recall_recovered", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
		"mode", "hybrid", "receipt", true, "cause", "embedding_available")
	s.log.Debug("recall_admit", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
		"profile_revision", profile.ConfigRevision)
	return vector, profile
}

// recallCohort builds the vector cohort from the pinned profile. A View never
// invents one: configuration is not snapshot state.
func recallCohort(profile seam.PalaceEmbeddingProfile) VectorCohort {
	return VectorCohort{Model: profile.Model, InputScheme: profile.InputScheme,
		ModelDigest: profile.ModelDigest, Dimensions: profile.Dimensions}
}
