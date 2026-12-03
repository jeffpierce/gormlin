package palace

// similarity_async_log_cause_test.go - the first read that waited on a build
// that failed reports the build's own typed cause, the one the next read's
// degradation block carries, typed or not (an untyped error is similarity_unavailable on both).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcFirstWaiterCause(t *testing.T, injected error, wantCause, wantNext string) {
	t.Helper()
	f := newSimcFixture(t, 4)
	for i := 0; i < 6; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	simcFailBuilds(t, f)
	similarityBuildHold = func(context.Context) error { time.Sleep(60 * time.Millisecond); return injected }
	req := seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: 1, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent}

	// First read: it waits on the build, which fails while it waits.
	_, err := f.service.SimilarityNeighbors(context.Background(), req)
	if err == nil || errorCause(err) != wantCause {
		t.Fatalf("first waiting read error = %v (cause %q), want cause %q", err, errorCause(err), wantCause)
	}
	// Next read: the retained failure answers with the same cause.
	reply, err2 := f.service.SimilarityNeighbors(context.Background(), req)
	d := reply.Degradation
	if err2 != nil || d == nil || d.Phase != "failed" || d.Cause != wantNext {
		t.Fatalf("next read = %+v (%v), want phase failed with cause %q", d, err2, wantNext)
	}
}

func TestSimilarityBuildFailedKeepsTypedCauseOfFirstWaiter(t *testing.T) {
	simcFirstWaiterCause(t, projectionUnavailable("injected bound", CauseProjectionBoundExceeded), CauseProjectionBoundExceeded, CauseProjectionBoundExceeded)
}

func TestSimilarityBuildFailedUntypedErrorAgreesWithNextRead(t *testing.T) {
	simcFirstWaiterCause(t, errors.New("injected kernel failure"), "similarity_unavailable", "similarity_unavailable") // s_join2: the two used to differ (projection_unavailable vs similarity_unavailable)
}
