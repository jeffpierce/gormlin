package palace

// recall_pinned.go — Gormlin-native. The recall stages over Views the caller
// already holds. RecallSingle and RecallMany acquire their View, then end here;
// the automatic whiff runs one query per prompt segment, so it acquires one
// ViewSet for the whole run and calls recallOnViews for every segment. Every
// segment is then ranked against the same Generation the whiff reads candidate
// bodies and authority claims from, and the run pays for one acquisition
// instead of one per segment. Nothing here crosses the seam: no View, vector or
// Generation leaves internal/palace.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// singleOnView runs stages 1 through 9 for one database over view and shapes
// the single-database page.
func (s *RecallService) singleOnView(ctx context.Context, op string, started time.Time, view View,
	normalized recallNormalized, vector []float32, profile seam.PalaceEmbeddingProfile) (seam.PalaceRecallPage, error) {
	database := view.Database()
	local, err := s.runLocal(ctx, op, view, normalized, vector, profile)
	if err != nil {
		s.doneLog(op, database, started, 0, local.searchMethod, "", "failed", "recall_stage_failed")
		return seam.PalaceRecallPage{}, err
	}
	page, err := s.singlePage(ctx, view, normalized, local, profile)
	if err != nil {
		return s.recallPageFailure(op, database, started, err)
	}
	if err := ctx.Err(); err != nil {
		return s.recallPageFailure(op, database, started, err)
	}
	s.doneLog(op, database, started, page.Count, page.SearchMethod, string(page.GateReasonCode), "completed", "")
	return page, nil
}

// manyOnViews runs each named database's arms over its member of views, in the
// caller's order, and merges them globally.
func (s *RecallService) manyOnViews(ctx context.Context, op string, started time.Time, views ViewSet, databases []string,
	normalized recallNormalized, vector []float32, profile seam.PalaceEmbeddingProfile) (seam.PalaceRecallPage, error) {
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

// recallOnViews is one recall over views the caller holds, with a query vector
// the caller already embedded under profile (nil means the dense arm cannot
// run, and the page says so exactly as a failed stage-0 embed would). One
// named database is the single-database call; several are the global merge in
// the caller's order. Admission is stage 0's own: the same query, limit and
// name rules refuse here as they refuse in RecallSingle and RecallMany.
func (s *RecallService) recallOnViews(ctx context.Context, views ViewSet, databases []string, opts seam.RecallOptions,
	vector []float32, profile seam.PalaceEmbeddingProfile) (seam.PalaceRecallPage, error) {
	op := string(seam.NewOpaqueID())
	started := time.Now()
	normalized, err := recallNormalize(opts)
	if err != nil {
		s.doneLog(op, "", started, 0, "", "", "refused", "recall_admission_refused")
		return seam.PalaceRecallPage{}, err
	}
	if len(databases) > 1 {
		if databases, err = recallNormalizeDatabases(databases); err != nil {
			s.doneLog(op, "", started, 0, "", "", "refused", "recall_databases_refused")
			return seam.PalaceRecallPage{}, err
		}
	}
	if views == nil || len(databases) == 0 {
		return seam.PalaceRecallPage{}, projectionUnavailable("The recall has no acquired views to read.", CauseProjectionUnavailable)
	}
	s.log.Debug("recall_admit", "module", string(seam.ModulePalaceRecall), "op", op, "databases", len(databases),
		"limit", normalized.Limit, "archive", normalized.Filter.Archive, "intent", normalized.Intent,
		"text_bytes", len(normalized.Query), "query_vector", len(vector) > 0, "views", "held_by_caller")
	if len(databases) == 1 {
		view, ok := views.View(databases[0])
		if !ok {
			s.doneLog(op, databases[0], started, 0, "", "", "failed", CauseProjectionUnavailable)
			return seam.PalaceRecallPage{}, projectionUnavailable("A named Palace database is not in the acquired view set.", CauseProjectionUnavailable)
		}
		return s.singleOnView(ctx, op, started, view, normalized, vector, profile)
	}
	return s.manyOnViews(ctx, op, started, views, databases, normalized, vector, profile)
}
