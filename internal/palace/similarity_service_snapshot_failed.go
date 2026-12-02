package palace

// similarity_service_snapshot_failed.go - the typed answers of a read against a retained failed build (moved from similarity_service_snapshot.go to keep it under 300 lines).

import (
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// failedRead is the typed degraded answer of a read while database's last
// build failed and its retry is not due (similarity_async_retain.go). The wire
// has one mode; phase "failed" and the typed cause tell it from a running build.
// A read logs this at DEBUG only: the ERROR belongs to the failed build.
func (p *SimilarityProjection) failedRead(f *similarityFailure, reader, answer string) *seam.PalaceSimilarityDegradation {
	p.diagnostic("debug", "failed_read", f.database, f.generation, f.at, "degraded", f.cause, "operation_id", f.operationID, "reader", reader,
		"attempt", f.attempt, "retry_after_ms", time.Until(f.retryAt).Milliseconds(), "answer", answer, "error", f.err)
	return &seam.PalaceSimilarityDegradation{Mode: seam.PalaceSimilarityDegradationBuilding, Cause: f.cause, Phase: similarityPhaseFailed,
		OperationID: f.operationID, ElapsedMS: time.Since(f.at).Milliseconds(), Answer: answer}
}

func similarityIsStale(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == CauseProjectionStale
}

// similarityStaleRounds bounds the catch-up rounds one current read runs while
// writes keep landing (gormlin_bugs:561). After it the read answers the last
// published state, stale, with the marker below, instead of riding the burst.
const similarityStaleRounds = 3

const (
	similarityPhaseStale = "stale"
	similarityCauseStale = "stale_generation"
)

// staleBoundRead is the degradation of a current read that stopped at its bound:
// the earlier state answers (state stale, answer "previous_state", as failedRead
// does), phase "stale" and cause "stale_generation" tell it from a running
// build; nothing runs and OperationID is empty. One DEBUG line names the
// attempts and the generations seen (built, then each round's current).
func (p *SimilarityProjection) staleBoundRead(database, reader string, built Generation, rounds int, seen []string, began time.Time) *seam.PalaceSimilarityDegradation {
	p.diagnostic("debug", "stale_bound", database, built, began, "degraded", similarityCauseStale, "reader", reader, "attempts", rounds,
		"built_generation", projectionDigestPrefix(built.Digest), "generations_seen", strings.Join(seen, ","), "answer", "previous_state",
		"effect", "writes kept landing during the catch-up; the last published state answers, stale")
	return &seam.PalaceSimilarityDegradation{Mode: seam.PalaceSimilarityDegradationBuilding, Cause: similarityCauseStale, Phase: similarityPhaseStale,
		ElapsedMS: time.Since(began).Milliseconds(), Answer: "previous_state"}
}
