package palace

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var simcOutageDatabases = [...]string{"main", "main_sessions"}

// Capture both sinks independently: a second owner cannot hide a WARN by
// sending it to the default logger instead of the Store's logger.
func simcOutageLogs(t *testing.T) (*slog.Logger, *simcLogBuffer, *simcLogBuffer) {
	t.Helper()
	logs, defaults := &simcLogBuffer{}, &simcLogBuffer{}
	logger := func(buffer *simcLogBuffer) *slog.Logger {
		return slog.New(slog.NewJSONHandler(buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	old := slog.Default()
	slog.SetDefault(logger(defaults))
	t.Cleanup(func() { slog.SetDefault(old) })
	return logger(logs), logs, defaults
}

func simcOutageStore(t *testing.T, dir string, log *slog.Logger, cfg EmbeddingConfig) *Store {
	t.Helper()
	store, err := Open(context.Background(), dir, "main", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(cfg)
	return store
}

func simcOutageSaveAcrossDatabases(t *testing.T, store *Store, logs *simcLogBuffer) {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	for _, database := range simcOutageDatabases {
		receipt, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
			CommandID: "save-during-outage-" + database, Database: database, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: "valve operation", Content: "frost_valve_override is off in winter"},
		})
		if err != nil || receipt.Memory.ID <= 0 {
			t.Fatalf("save in %s: %+v, %v", database, receipt, err)
		}
	}
	simcWaitOutageAttempts(t, logs)
}

func simcWaitOutageAttempts(t *testing.T, logs *simcLogBuffer) {
	t.Helper()
	for _, database := range simcOutageDatabases {
		// This receipt follows persistence of the failed automatic job. The
		// caller closes the owner before counting, joining the worker and the
		// subsequent retry-schedule log even if the receipt happened just now.
		simcWaitLines(t, logs, 1, `"msg":"palace automatic embedding"`, `"outcome":"failed"`, `"database":"`+database+`"`)
	}
}

func TestCrossDatabaseOutageWarnsOnceAndWhiffNamesTransportFailure(t *testing.T) {
	log, logs, defaults := simcOutageLogs(t)
	config := EmbeddingConfig{Revision: 1, OllamaURL: simcClosedPort(t), Model: "test-embed:latest", TimeoutSeconds: 5}
	store := simcOutageStore(t, t.TempDir(), log, config)
	citationCreateDatabase(t, store, "main_sessions")
	ctx := context.Background()
	owner := NewIndexService(ctx, store)
	t.Cleanup(func() { _ = owner.Close() })
	simcOutageSaveAcrossDatabases(t, store, logs)

	authority := NewAuthorityProjection(store, log)
	recall := NewRecallService(store, NewStoreRecallEmbedder(store), authority, authority, log)
	whiff := NewWhiffPipeline(WhiffPipelineConfig{Recall: recall, Source: store,
		Embedder: NewStoreWhiffEmbedder(store), Databases: []string{"main"}, Log: log})
	if got := whiff.Run(ctx, "Review the frost_valve_override before winter. The maintenance team needs a clear checklist.", ""); !got.Degraded {
		t.Fatalf("expected the chat turn to degrade with the embedder down: %+v", got)
	}
	if _, err := recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "frost valve operation", Limit: 5}}); err != nil {
		t.Fatal(err)
	}

	_ = owner.Close()
	count := func(parts ...string) int { return simcCountLines(logs, parts...) + simcCountLines(defaults, parts...) }
	const warn = `"level":"WARN"`
	const recallDegraded = `"msg":"recall_degraded"`
	total, retry, degraded := count(warn), count(warn, simcRetryMsg), count(warn, recallDegraded)
	rootCause := count(warn, recallDegraded, `"stage":"whiff_segmentation"`, `"error_cause":"embedding_transport"`)
	// The chat turn ran first, so expect its single recall warning, not a
	// second WARN from the explicit recall or a WARN without the typed cause.
	t.Logf("WARN total=%d, automatic retry=%d, recall degraded=%d, whiff transport cause=%d (store=%d, default=%d)",
		total, retry, degraded, rootCause, simcCountLines(logs, warn), simcCountLines(defaults, warn))
	if total != 2 || retry != 1 || degraded != 1 || rootCause != 1 {
		t.Fatalf("wanted exactly one retry WARN and one recall WARN naming embedding_transport:\nstore:\n%s\ndefault:\n%s",
			simcWarnLines(logs), simcWarnLines(defaults))
	}
}

func TestCrossDatabaseRestartWithEmbedderDownWarnsOnce(t *testing.T) {
	log, logs, defaults := simcOutageLogs(t)
	backoff := autoEmbedRetryBackoff
	t.Cleanup(func() { autoEmbedRetryBackoff = backoff })
	ctx, dir := context.Background(), t.TempDir()
	config := EmbeddingConfig{Revision: 1, OllamaURL: simcClosedPort(t), Model: "test-embed:latest", TimeoutSeconds: 5}
	beforeLogs := &simcLogBuffer{}
	before := simcOutageStore(t, dir, slog.New(slog.NewJSONHandler(beforeLogs, nil)), config)
	owner := NewIndexService(ctx, before)
	t.Cleanup(func() { _ = owner.Close() })
	citationCreateDatabase(t, before, "main_sessions")
	simcOutageSaveAcrossDatabases(t, before, beforeLogs)
	_ = owner.Close()
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	autoEmbedRetryBackoff = []time.Duration{75 * time.Millisecond}
	store := simcOutageStore(t, dir, log, config)
	restarted := NewIndexService(ctx, store)
	t.Cleanup(func() { _ = restarted.Close() })
	simcWaitOutageAttempts(t, logs)
	_ = restarted.Close()

	const warn = `"level":"WARN"`
	total := simcCountLines(logs, warn) + simcCountLines(defaults, warn)
	retry := simcCountLines(logs, warn, simcRetryMsg) + simcCountLines(defaults, warn, simcRetryMsg)
	rearm := simcCountLines(logs, simcRetryMsg, `"level":"INFO"`, `"cause":"failed_before_open"`)
	t.Logf("after restart: WARN total=%d, automatic retry=%d; INFO re-arms=%d (store WARN=%d, default WARN=%d)",
		total, retry, rearm, simcCountLines(logs, warn), simcCountLines(defaults, warn))
	if total != 1 || retry != 1 || rearm != len(simcOutageDatabases) {
		t.Fatalf("wanted one WARN after a new failure and INFO re-arms for both databases:\nstore:\n%s\ndefault:\n%s",
			simcWarnLines(logs), simcWarnLines(defaults))
	}
}
