package palace

// simc_review_retry_test.go — the review of 35e97d803 (Prime ruling R2,
// gormlin_bugs:518): a failed automatic embedding retries by itself with
// backoff and, once the embedder is back, lands through the similarity write
// hook with no read. On 35e97d803 it does not compile (autoEmbedRetryBackoff is
// new); the behavior it pins did not exist there (auto_embed.go only ever ran
// "queued" jobs).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// R2: embedder down at save -> job failed, neighbors pending; embedder back ->
// the job retries on its own and the write hook lands the neighbor lists with
// no read in between.
func TestFailedAutoEmbedRetriesAndLandsNeighborsWhenEmbedderReturns(t *testing.T) {
	saved := autoEmbedRetryBackoff
	autoEmbedRetryBackoff = []time.Duration{100 * time.Millisecond}
	t.Cleanup(func() { autoEmbedRetryBackoff = saved })
	var up atomic.Bool
	up.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case r.URL.Path == "/api/embed" && up.Load():
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.6,0.8,0.0]]}`)
		default:
			http.Error(w, "embedder down", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 5})
	logs := &simcLogBuffer{}
	cohort := func(ctx context.Context) (VectorCohort, error) {
		view, err := store.AcquireView(ctx, "main")
		if err != nil {
			return VectorCohort{}, err
		}
		defer view.Release()
		stats, err := view.VectorCohorts(ctx)
		for _, stat := range stats {
			if cohortComplete(stat.Cohort) {
				return stat.Cohort, nil
			}
		}
		return VectorCohort{}, errors.Join(err, fmt.Errorf("no complete cohort in %+v", stats))
	}
	projection := NewSimilarityProjection(store, func(context.Context) (SimilarityPolicy, uint64, error) {
		return SimilarityPolicy{Threshold: 0.65, TopK: 10}, 1, nil
	}, cohort, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	service := NewSimilarityService(store, projection)
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	first := similarityTestSaveMemory(t, store, "main", "save-first", "first")
	simcWaitAutoEmbed(t, store, first, "indexed")
	read := func(id int64) seam.PalaceSimilarityNeighborsReply {
		reply, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: id, Limit: 10,
			Freshness: seam.PalaceSimilarityFreshnessCurrent})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	read(first)

	up.Store(false)
	second := similarityTestSaveMemory(t, store, "main", "save-second", "second")
	simcWaitAutoEmbed(t, store, second, "failed")
	if reply := read(second); reply.State != "pending" || simcReplyField(t, reply, "embedding_state") != "failed" {
		t.Fatalf("while the embedder is down: state %q embedding_state %q, want pending/failed", reply.State, simcReplyField(t, reply, "embedding_state"))
	}

	up.Store(true)
	deadline := time.Now().Add(10 * time.Second)
	for {
		projection.mu.Lock()
		b := projection.built["main"]
		landed := b != nil && len(b.neighbors[second]) == 1 && b.neighbors[second][0].Target == first
		projection.mu.Unlock()
		if landed {
			break
		}
		if time.Now().After(deadline) {
			state, cause := autoEmbedState(store, second)
			t.Fatalf("embedder back, but the neighbor list never landed by itself (job %s %s)", state, cause)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := read(second); got.State != "ready" || len(got.Records) != 1 {
		t.Fatalf("after landing: %+v", got)
	}
}

func simcWaitAutoEmbed(t *testing.T, store *Store, id int64, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		state, cause := autoEmbedState(store, id)
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto-embed of %d is %s (%s), want %s", id, state, cause, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func simcCountLines(logs *simcLogBuffer, parts ...string) int {
	logs.mu.Lock()
	defer logs.mu.Unlock()
	n := 0
	for _, line := range strings.Split(logs.buf.String(), "\n") {
		all := true
		for _, part := range parts {
			all = all && strings.Contains(line, part)
		}
		if all {
			n++
		}
	}
	return n
}

// Jeff 2026-12-01 14:22/14:27 PT: an embedder outage while saves land is ONE
// WARN, each retry an INFO receipt, giving up ONE ERROR with the cause, and the
// first success afterwards one INFO recovered line that re-queues the stuck job.
func TestAutoEmbedOutageWarnsOnceGivesUpWithOneErrorThenRecovers(t *testing.T) {
	backoff, giveUp := autoEmbedRetryBackoff, autoEmbedRetryGiveUp
	autoEmbedRetryBackoff, autoEmbedRetryGiveUp = []time.Duration{40 * time.Millisecond}, 300*time.Millisecond
	t.Cleanup(func() { autoEmbedRetryBackoff, autoEmbedRetryGiveUp = backoff, giveUp })
	var up atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case r.URL.Path == "/api/embed" && up.Load():
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.6,0.8,0.0]]}`)
		default:
			http.Error(w, "embedder down", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	logs := &simcLogBuffer{}
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 5})
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	stuck := similarityTestSaveMemory(t, store, "main", "save-stuck", "stuck")
	deadline := time.Now().Add(10 * time.Second)
	for simcCountLines(logs, `"outcome":"gave_up"`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the outage was never given up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	retries := simcCountLines(logs, `"outcome":"requeued"`)
	time.Sleep(300 * time.Millisecond)
	retry := `"msg":"palace automatic embedding retry"`
	if after := simcCountLines(logs, `"outcome":"requeued"`); after != retries || retries < 2 {
		t.Fatalf("retries before giving up %d, after %d: want >=2 and none after giving up", retries, after)
	}
	warns, errs := simcCountLines(logs, retry, `"level":"WARN"`), simcCountLines(logs, retry, `"level":"ERROR"`)
	if warns != 1 || errs != 1 || simcCountLines(logs, retry, `"level":"INFO"`, `"outcome":"scheduled"`) < 1 {
		t.Fatalf("outage logged %d WARN, %d ERROR (want 1 and 1) and no INFO retry receipts", warns, errs)
	}
	if simcCountLines(logs, retry, `"level":"ERROR"`, `"database":"main"`, `"stuck_jobs":1`) != 1 {
		t.Fatal("the give-up ERROR does not name the database and stuck_jobs=1")
	}
	if state, _ := autoEmbedState(store, stuck); state != "failed" {
		t.Fatalf("given-up job state %q, want failed", state)
	}
	up.Store(true)
	fresh := similarityTestSaveMemory(t, store, "main", "save-fresh", "fresh")
	simcWaitAutoEmbed(t, store, fresh, "indexed")
	simcWaitAutoEmbed(t, store, stuck, "indexed")
	if got := simcCountLines(logs, retry, `"level":"INFO"`, `"outcome":"recovered"`); got != 1 {
		t.Fatalf("recovered lines = %d, want 1", got)
	}
}
