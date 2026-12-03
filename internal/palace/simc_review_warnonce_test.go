package palace

// simc_review_warnonce_test.go — review of a07a5b834 (R1, R2; jeff:167 17:29
// PT, gormlin:284, gormlin_bugs:545). R1: a streak is failures with no success
// in between, whatever the cause text: ten failures alternating two causes are
// one WARN. R2: an embedder outage is one WARN across every logger, however
// many retries and stuck jobs; each failed request is still an INFO receipt
// with its cause. Each test fails on a07a5b834.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSimilarityStreakOfAlternatingCausesWarnsOnce(t *testing.T) {
	f := newSimcFixture(t, 4)
	f.projection.stopWrites() // only this test's attempts run
	a := f.add(t, "a", simcPlane(4, 0, 1, 1))
	f.add(t, "b", simcPlane(4, 0, 1, 0.9))
	f.neighbors(t, a, 0)
	similarityTestSetVector(t, f.store, "main", a, simcPlane(4, 0, 1, 0.95)) // so the read below has work to do
	causes := []string{"vector scan failed: disk", "vector scan failed: cohort"}
	for i := 0; i < 10; i++ {
		view, err := f.store.AcquireView(context.Background(), "main")
		if err != nil {
			t.Fatal(err)
		}
		err = f.projection.rebuildHeld(context.Background(), simcFaultView{View: view, err: errors.New(causes[i%2])}, false)
		view.Release()
		if err == nil {
			t.Fatal("the induced failure did not fail")
		}
	}
	warns := simcCountLines(f.logs, simcProjectionMsg, `"level":"WARN"`)
	pending := simcCountLines(f.logs, simcProjectionMsg, `"level":"INFO"`, `"outcome":"pending"`)
	if warns != 1 || pending != 9 {
		t.Fatalf("10 failures alternating two causes: %d WARN (want 1), %d INFO pending (want 9):\n%s", warns, pending, f.logs.buf.String())
	}
	if simcCountLines(f.logs, simcProjectionMsg, `"level":"WARN"`, `"consecutive_failures":3`, causes[0], causes[1]) != 1 {
		t.Fatalf("the WARN is not at the 3rd failure naming the latest and the distinct causes:\n%s", f.logs.buf.String())
	}
	f.neighbors(t, a, 0) // a success ends the streak
	if got := simcCountLines(f.logs, simcProjectionMsg, `"level":"INFO"`, `"outcome":"recovered"`, `"failed_attempts":10`); got != 1 {
		t.Fatalf("recovered lines naming 10 failed attempts = %d, want 1:\n%s", got, f.logs.buf.String())
	}
}

// simcClosedPort returns a URL on a loopback port that nothing listens on.
func simcClosedPort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return "http://" + addr
}

func simcWaitLines(t *testing.T, logs *simcLogBuffer, want int, parts ...string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for simcCountLines(logs, parts...) < want {
		if time.Now().After(deadline) {
			t.Fatalf("waited for %d lines matching %v:\n%s", want, parts, logs.buf.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const simcRequestMsg = `"msg":"palace embedding request"`

// An outage after the database has vectors: one save embedded, then the
// embedder's port closes; three saves land, their jobs retry five times. Then
// recall runs five times during the outage, and the jobs retry once more.
//
// The test fires each retry itself once all three jobs have failed, the order
// the 30 s production timer sees when a refused request fails in milliseconds.
// It used to wait for five rounds of a 40 ms timer that re-queued all 3 jobs
// together. When one job took longer than 40 ms (a loaded runner), the timer
// re-queued the job that had just failed before the worker picked its next one,
// the worker took it again (lowest memory id first) and the third job waited
// queued: CI run 46845880429 attempted memories 2, 3 and 4 159, 118 and 4
// times in 15 s, with 4 such rounds. No job was lost; the wait never came.
func TestEmbedderOutageIsOneWarnAcrossAllLoggers(t *testing.T) {
	backoff := autoEmbedRetryBackoff
	autoEmbedRetryBackoff = []time.Duration{time.Hour} // simcFireAutoRetry fires each retry
	t.Cleanup(func() { autoEmbedRetryBackoff = backoff })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.6,0.8,0.0]]}`)
	}))
	ctx, logs := context.Background(), &simcLogBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	config := EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 5}
	store.ConfigureEmbedding(config)
	projection := NewSimilarityProjection(store, func(context.Context) (SimilarityPolicy, uint64, error) {
		return SimilarityPolicy{Threshold: 0.65, TopK: 10}, 1, nil
	}, similarityTestCohortReader(3), log)
	t.Cleanup(func() { _ = projection.Close() })
	owner := NewIndexService(ctx, store)
	t.Cleanup(func() { _ = owner.Close() })
	first := simcStampedSave(t, store, "save-first", "first")
	simcWaitAutoEmbed(t, store, first, "indexed")
	server.Close() // the embedder goes away: its port is closed from here on

	stuck := make([]int64, 3)
	for i := range stuck {
		stuck[i] = simcStampedSave(t, store, fmt.Sprintf("save-stuck-%d", i), fmt.Sprintf("stuck %d", i))
	}
	for failures := 1; failures <= 5; failures++ {
		simcWaitEachFailed(t, logs, stuck, failures)
		simcFireAutoRetry(owner, "main")
	}
	simcWaitEachFailed(t, logs, stuck, 6)
	requeued := simcCountLines(logs, `"msg":"palace automatic embedding retry"`, `"outcome":"requeued"`, `"requeued":3`)
	failed := simcCountLines(logs, simcRequestMsg, `"outcome":"failed"`)
	if warns := simcCountLines(logs, `"level":"WARN"`); warns != 1 || failed != 18 || requeued != 5 {
		t.Fatalf("outage with 5 retries x 3 stuck jobs: %d WARN in total (want 1), %d failed request receipts (want 18), %d re-queues of all 3 (want 5):\n%s", warns, failed, requeued, logs.buf.String())
	}
	if got := simcCountLines(logs, simcRequestMsg, `"outcome":"failed"`, `"level":"INFO"`, `"stage":"embed_post"`, `"cause":"`); got != failed {
		t.Fatalf("failed request receipts at INFO with stage and cause = %d of %d", got, failed)
	}

	authority := NewAuthorityProjection(store, log) // wired as cmd/gormlin/palace_recall.go does
	recall := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	for i := 0; i < 5; i++ {
		if _, err := recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
			RecallOptions: seam.RecallOptions{Query: "stuck memory", Limit: 5}}); err != nil {
			t.Fatal(err)
		}
	}
	simcFireAutoRetry(owner, "main") // the outage goes on after the recalls
	simcWaitEachFailed(t, logs, stuck, 7)
	if warns := simcCountLines(logs, `"level":"WARN"`); warns != 2 || simcCountLines(logs, `"msg":"recall_degraded"`, `"level":"WARN"`) != 1 {
		t.Fatalf("5 recalls during the outage, then a retry: %d WARN in total, want 2 (the outage's and recall's one):\n%s", warns, simcWarnLines(logs))
	}
}

// simcWaitEachFailed waits until every job in ids has failed want times.
func simcWaitEachFailed(t *testing.T, logs *simcLogBuffer, ids []int64, want int) {
	t.Helper()
	for _, id := range ids {
		simcWaitLines(t, logs, want, `"msg":"palace automatic embedding"`, `"outcome":"failed"`, fmt.Sprintf(`"memory_id":%d,`, id))
	}
}

// simcFireAutoRetry does now what the database's retry timer does when it
// fires: the armed timer is stopped and the failed jobs are re-queued.
func simcFireAutoRetry(owner *IndexService, database string) {
	owner.mu.Lock()
	if r := owner.autoRetry[database]; r != nil && r.timer != nil {
		r.timer.Stop()
	}
	owner.mu.Unlock()
	owner.fireAutoRetry(database)
}

// A restart with the embedder down: the failed job of the earlier process is
// re-armed at INFO, and the outage is one WARN in total, however many retries.
func TestRestartWithEmbedderDownIsOneWarnAcrossAllLoggers(t *testing.T) {
	backoff := autoEmbedRetryBackoff
	autoEmbedRetryBackoff = []time.Duration{40 * time.Millisecond}
	t.Cleanup(func() { autoEmbedRetryBackoff = backoff })
	ctx, dir := context.Background(), t.TempDir()
	config := EmbeddingConfig{Revision: 1, OllamaURL: simcClosedPort(t), Model: "test-embed:latest", TimeoutSeconds: 5}
	before, err := Open(ctx, dir, "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	before.ConfigureEmbedding(config)
	owner := NewIndexService(ctx, before)
	stuck := simcStampedSave(t, before, "save-stuck", "stuck")
	simcWaitAutoEmbed(t, before, stuck, "failed")
	_ = owner.Close()
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	logs := &simcLogBuffer{}
	store, err := Open(ctx, dir, "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(config)
	owner = NewIndexService(ctx, store)
	t.Cleanup(func() { _ = owner.Close() })
	simcWaitLines(t, logs, 5, `"msg":"palace automatic embedding retry"`, `"outcome":"requeued"`, `"requeued":1`)
	if warns := simcCountLines(logs, `"level":"WARN"`); warns != 1 {
		t.Fatalf("restart with the embedder down, 5 retries: %d WARN in total, want 1:\n%s", warns, simcWarnLines(logs))
	}
}

func simcWarnLines(logs *simcLogBuffer) string {
	logs.mu.Lock()
	defer logs.mu.Unlock()
	var out []string
	for _, line := range strings.Split(logs.buf.String(), "\n") {
		if strings.Contains(line, `"level":"WARN"`) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// simcStampedSave saves like a real caller does: with a writer stamp (an
// unstamped write logs its own WARN, which is not the outage's).
func simcStampedSave(t *testing.T, store *Store, commandID, subject string) int64 {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	receipt, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: commandID, Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject + " content"}})
	if err != nil {
		t.Fatalf("save memory %s: %v", commandID, err)
	}
	return receipt.Memory.ID
}
