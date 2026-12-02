package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Matching freshness words do not prove matching snapshots or pins. Empty,
// unavailable, or rebuilding states cannot establish observed counts.
func similarityCoverageMatches(sim seam.PalaceSimilarityNeighborsReply, cov seam.PalaceIndexCoverageReply) bool {
	return sim.Database == cov.Database && coverageCompleted(sim.State) && coverageCompleted(cov.State) &&
		sim.Generation.Sequence == cov.Generation.Sequence && sim.Generation.Digest == cov.Generation.Digest &&
		sim.Generation.GraphRevision == cov.Generation.GraphRevision && sim.Generation.Digest != "" &&
		sim.ConfigRevision == cov.ConfigRevision && sim.Cohort.Model != "" && sim.Cohort.InputScheme != "" &&
		sim.Cohort.Dimensions > 0 && sim.Cohort.Model == cov.Cohort.Model &&
		sim.Cohort.InputScheme == cov.Cohort.InputScheme &&
		sim.Cohort.Dimensions == cov.Cohort.Dimensions
}

// "pending" is a ready projection answering for one memory whose vector has not
// landed yet (internal/palace/similarity_pending.go): its snapshot, cohort and
// counts are the projection's, so the coverage join still holds.
func coverageCompleted(state string) bool {
	return state == "ready" || state == "stale" || state == "pending"
}

func similarityCoverageUnavailable(reason string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryExplicitPolicyOnly,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:   "Similarity coverage is unavailable for this snapshot. Refresh and try again.",
		CauseType: seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity", Type: reason, Reason: reason,
			Message: "The similarity and coverage observations could not be matched."}}
}

func (s *similarityCoverageReader) logCoverageMismatch(database string, sim seam.PalaceSimilarityNeighborsReply,
	cov seam.PalaceIndexCoverageReply, attempts int) {
	log := s.log
	if log == nil {
		log = slog.Default()
	}
	log.Warn("palace similarity coverage unavailable", "module", string(seam.ModulePalaceSimilarity),
		"operation", "similarity_coverage_join", "database", database, "attempts", attempts,
		"similarity_generation", sim.Generation.Sequence, "similarity_digest", sim.Generation.Digest,
		"similarity_graph_revision", sim.Generation.GraphRevision, "similarity_cohort_model", sim.Cohort.Model,
		"similarity_config_revision", sim.ConfigRevision, "similarity_state", sim.State,
		"coverage_generation", cov.Generation.Sequence, "coverage_digest", cov.Generation.Digest,
		"coverage_graph_revision", cov.Generation.GraphRevision, "coverage_cohort_model", cov.Cohort.Model,
		"coverage_config_revision", cov.ConfigRevision, "coverage_state", cov.State, "coverage_pin_status", cov.PinStatus,
		"cause", "coverage_stamp_mismatch", "effect", "coverage counts not returned")
}

func (s *similarityCoverageReader) logCoverageReread(database string, attempt int, effect string) {
	log := s.log
	if log == nil {
		log = slog.Default()
	}
	log.Info("palace similarity coverage reread", "module", string(seam.ModulePalaceSimilarity),
		"operation", "similarity_coverage_join", "database", database, "attempt", attempt,
		"cause", "coverage_stamp_mismatch", "effect", effect, "receipt", true)
}
