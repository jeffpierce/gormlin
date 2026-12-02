package palace

// similarity_service_snapshot_failed.go - the typed answers of a read against a retained failed build (moved from similarity_service_snapshot.go to keep it under 300 lines).

import (
	"context"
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

// catchUpNow brings database's state to its current View on the caller's path:
// a restamp, a re-derivation or a few rows, never a full build.
func (p *SimilarityProjection) catchUpNow(ctx context.Context, database string) error {
	view, err := p.store.AcquireView(ctx, database)
	if err != nil {
		return err
	}
	defer view.Release()
	return p.rebuildHeld(ctx, view, true)
}

func similarityIsStale(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == CauseProjectionStale
}

// similarityStaleRounds bounds the catch-up rounds one current read runs while
// writes keep landing (gormlin_bugs:561). After it the read answers the last
// published state, stale, with the marker below, instead of riding the burst.
const similarityStaleRounds = 3

// similarityReadRounds is one read's budget, shared by selectForRead and the
// caller's own retry loop (neighbors, stats), so a re-select after a superseded
// selection spends from the same budget instead of starting a fresh one.
type similarityReadRounds struct {
	began time.Time
	n     int      // catch-ups run and selections superseded so far
	seen  []string // digest prefixes of the current generations met
}

func newSimilarityReadRounds() *similarityReadRounds { return &similarityReadRounds{began: time.Now()} }

func (r *similarityReadRounds) spent() bool { return r.n >= similarityStaleRounds }

// supersede counts a selection the caller could not use; true once twice the
// bound has gone by, when even a selection replaced between select and read on
// every attempt stops the read.
func (r *similarityReadRounds) supersede() bool {
	r.n++
	return r.n >= 2*similarityStaleRounds
}

const (
	similarityPhaseStale = "stale"
	similarityCauseStale = "stale_generation"
)

// staleBoundRead is the degradation of a current read that stopped at its bound:
// the earlier state answers (state stale, answer "previous_state", as failedRead
// does), phase "stale" and cause "stale_generation" tell it from a running
// build; nothing runs and OperationID is empty. One DEBUG line names the
// attempts and the generations seen (built, then each round's current).
// answer is "previous_state", or "none" when no state could answer (effect says why).
func (p *SimilarityProjection) staleBoundRead(database, reader string, built Generation, r *similarityReadRounds, answer, effect string) *seam.PalaceSimilarityDegradation {
	p.diagnostic("debug", "stale_bound", database, built, r.began, "degraded", similarityCauseStale, "reader", reader, "attempts", r.n,
		"built_generation", projectionDigestPrefix(built.Digest), "generations_seen", strings.Join(r.seen, ","), "answer", answer, "effect", effect)
	return &seam.PalaceSimilarityDegradation{Mode: seam.PalaceSimilarityDegradationBuilding, Cause: similarityCauseStale, Phase: similarityPhaseStale,
		ElapsedMS: time.Since(r.began).Milliseconds(), Answer: answer}
}

// unansweredRead is the degradation of a read that ends with no records: its
// selection cannot answer (an on-demand state whose generation's View is gone,
// or a selection replaced on every attempt) and its budget is spent or a
// degradation already stands. d (nil: the stale bound's own) answers "none".
func (p *SimilarityProjection) unansweredRead(database, reader, effect string, built Generation, d *seam.PalaceSimilarityDegradation, r *similarityReadRounds) *seam.PalaceSimilarityDegradation {
	if d == nil {
		return p.staleBoundRead(database, reader, built, r, "none", effect)
	}
	out := *d
	out.Answer = "none"
	p.diagnostic("debug", "read_unanswered", database, built, r.began, "degraded", out.Cause, "reader", reader, "phase", out.Phase,
		"operation_id", out.OperationID, "attempts", r.n, "answer", "none", "effect", effect)
	return &out
}
