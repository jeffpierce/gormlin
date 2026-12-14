package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// "pending" is a ready projection answering for one memory whose vector has not
// landed yet (internal/palace/similarity_pending.go); like "ready" and "stale"
// it is a built index.
func coverageCompleted(state string) bool {
	return state == "ready" || state == "stale" || state == "pending"
}

func similarityCoverageUnavailable(reason string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryExplicitPolicyOnly,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:   "Similarity coverage is unavailable on this host.",
		CauseType: seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity", Type: reason, Reason: reason,
			Message: "The index-coverage service is not wired."}}
}

func (s *similarityCoverageReader) logStampedUnbuilt(database, state string) {
	log := s.log
	if log == nil {
		log = slog.Default()
	}
	log.Info("palace similarity stamped read has no built index; reading current", "module", string(seam.ModulePalaceSimilarity),
		"operation", "similarity_neighbors", "database", database, "stamped_state", state, "effect", "index built by a current read", "receipt", true)
}
