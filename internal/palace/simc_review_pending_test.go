package palace

// simc_review_pending_test.go — the review of 35e97d803 (Prime ruling, gormlin_bugs:518):
// R2 a memory whose vector is pending is never "ready" with an empty list
// (the retry half is simc_review_retry_test.go); R3 one WARN per catch-up
// outage plus one INFO recovered line. Both compile and fail on 35e97d803.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcReplyField(t *testing.T, reply any, field string) string {
	t.Helper()
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	value, _ := fields[field].(string)
	return value
}

// R2: a live memory with no vector reads as pending with its cause and its
// embedding job, and graph context from it says vector_pending, not ready.
func TestSimilarityPendingVectorIsNeverAQuietEmptyList(t *testing.T) {
	f := newSimcFixture(t, 4)
	a := f.add(t, "a", simcPlane(4, 0, 1, 1))
	f.add(t, "b", simcPlane(4, 0, 1, 0.9))
	f.neighbors(t, a, 0)
	pending := similarityTestSaveMemory(t, f.store, "main", "save-pending", "saved while the embedder is down")
	reply := f.neighbors(t, pending, 0)
	if reply.State != "pending" || simcReplyField(t, reply, "cause") != "vector_pending" || simcReplyField(t, reply, "embedding_state") != "queued" {
		t.Fatalf("pending memory neighbors: state %q cause %q embedding_state %q, want pending/vector_pending/queued",
			reply.State, simcReplyField(t, reply, "cause"), simcReplyField(t, reply, "embedding_state"))
	}
	ctxReply, err := NewGraphContextService(f.store, slog.New(slog.DiscardHandler)).GraphContext(context.Background(),
		seam.PalaceGraphContextQuery{Database: "main", SeedIDs: []int64{pending}, Depth: 1, Mode: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if ctxReply.SimilarityState != "vector_pending" {
		t.Fatalf("graph context similarity_state = %q, want vector_pending", ctxReply.SimilarityState)
	}
}

// R3 (gormlin:284): five consecutive failed catch-ups of one outage log one
// WARN, INFO for the rest, then one INFO recovered line when it clears.
func TestSimilarityCatchUpWarnsOncePerOutage(t *testing.T) {
	logs := &simcLogBuffer{}
	store := similarityTestOpenStore(t)
	var mu sync.Mutex
	var failing error
	projection := NewSimilarityProjection(store, func(context.Context) (SimilarityPolicy, uint64, error) {
		mu.Lock()
		defer mu.Unlock()
		return SimilarityPolicy{Threshold: 0.65, TopK: 10}, 1, failing
	}, similarityTestCohortReader(4), slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	service := NewSimilarityService(store, projection)
	a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
	similarityTestSetVector(t, store, "main", a, simcPlane(4, 0, 1, 1))
	if _, err := service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a,
		Limit: 10, Freshness: seam.PalaceSimilarityFreshnessCurrent}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // let the write hook settle
	mu.Lock()
	failing = errors.New("policy reader unavailable")
	mu.Unlock()
	for i := 0; i < 5; i++ {
		projection.catchUpWritten(context.Background(), "main")
	}
	mu.Lock()
	failing = nil
	mu.Unlock()
	projection.catchUpWritten(context.Background(), "main")
	warns, infos, recovered := 0, 0, 0
	logs.mu.Lock()
	for _, line := range strings.Split(logs.buf.String(), "\n") {
		if !strings.Contains(line, `"operation":"projection_incremental"`) {
			continue
		}
		switch {
		case strings.Contains(line, `"level":"WARN"`):
			warns++
		case strings.Contains(line, `"outcome":"pending"`):
			infos++
		case strings.Contains(line, `"outcome":"recovered"`):
			recovered++
		}
	}
	logs.mu.Unlock()
	if warns != 1 || infos < 4 || recovered != 1 {
		t.Fatalf("one outage of 5 failures logged %d WARN (want 1), %d INFO pending (want >=4), %d recovered (want 1)", warns, infos, recovered)
	}
}
