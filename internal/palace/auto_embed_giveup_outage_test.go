package palace

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAutomaticEmbeddingGiveUpIsOneErrorAcrossDatabases(t *testing.T) {
	for _, restart := range []bool{false, true} {
		name := "live"
		if restart {
			name = "restart"
		}
		t.Run(name, func(t *testing.T) {
			log, logs, defaults := simcOutageLogs(t)
			dir := t.TempDir()
			cfg := EmbeddingConfig{Revision: 1, OllamaURL: simcClosedPort(t), Model: "test-embed:latest", TimeoutSeconds: 5}
			store := simcOutageStore(t, dir, log, cfg)
			citationCreateDatabase(t, store, "main_sessions")
			owner := NewIndexService(context.Background(), store)
			t.Cleanup(func() { _ = owner.Close() })

			ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
			if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
				CommandID: "second-session", Database: "main_sessions", Action: "save",
				Memory: seam.PalaceMemory{MemoryType: "note", Subject: "second session", Content: "one more missing vector"},
			}); err != nil {
				t.Fatal(err)
			}
			simcOutageSaveAcrossDatabases(t, store, logs)
			simcWaitLines(t, logs, 3, `"msg":"palace automatic embedding"`, `"outcome":"failed"`)
			// Joining the first owner drains retry-schedule receipts and stops
			// its timers before the real store restart.
			if restart {
				_ = owner.Close()
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store = simcOutageStore(t, dir, log, cfg)
				owner = NewIndexService(context.Background(), store)
				t.Cleanup(func() { _ = owner.Close() })
				for _, db := range simcOutageDatabases {
					simcWaitLines(t, logs, 1, simcRetryMsg, `"level":"INFO"`, `"cause":"failed_before_open"`, `"database":"`+db+`"`)
				}
			} else {
				for _, db := range simcOutageDatabases {
					simcWaitLines(t, logs, 1, simcRetryMsg, `"database":"`+db+`"`)
				}
			}

			// Expire both retry windows deterministically. Fire real retry
			// callbacks without waiting two hours or relying on a short race
			// between startup and a test-only timer.
			owner.mu.Lock()
			for _, db := range simcOutageDatabases {
				r := owner.autoRetry[db]
				if r == nil || r.timer == nil {
					owner.mu.Unlock()
					t.Fatalf("%s has no armed retry", db)
				}
				r.timer.Stop()
				r.since = time.Now().Add(-autoEmbedRetryGiveUp)
			}
			owner.mu.Unlock()
			for _, db := range simcOutageDatabases {
				owner.fireAutoRetry(db)
			}
			// Wait for each database's own gave_up INFO before Close. A bare
			// count of 2 gave_up lines was also met by the aggregate ERROR plus
			// the first INFO, and Close then cancelled the second worker before
			// it logged (seen on Windows CI run 46803729620; -cpu=1 reproduces).
			for _, db := range simcOutageDatabases {
				simcWaitLines(t, logs, 1, simcRetryMsg, `"outcome":"gave_up"`, `"level":"INFO"`, `"database":"`+db+`"`)
			}
			_ = owner.Close()
			const errorLevel = `"level":"ERROR"`
			errors := simcCountLines(logs, simcRetryMsg, errorLevel) + simcCountLines(defaults, simcRetryMsg, errorLevel)
			aggregate := simcCountLines(logs, simcRetryMsg, errorLevel, `"stuck_by_database":{"main":1,"main_sessions":2}`)
			info := simcCountLines(logs, simcRetryMsg, `"outcome":"gave_up"`, `"level":"INFO"`)
			t.Logf("give-up ERROR=%d; aggregate with main=1/main_sessions=2=%d; per-database INFO=%d", errors, aggregate, info)
			if errors != 1 || aggregate != 1 || info != 2 ||
				simcCountLines(logs, simcRetryMsg, `"level":"INFO"`, `"outcome":"gave_up"`, `"database":"main"`, `"stuck_jobs":1`) != 1 ||
				simcCountLines(logs, simcRetryMsg, `"level":"INFO"`, `"outcome":"gave_up"`, `"database":"main_sessions"`, `"stuck_jobs":2`) != 1 {
				t.Fatalf("want one aggregate ERROR with counts, and two INFO details; got ERROR=%d, aggregate=%d, INFO=%d", errors, aggregate, info)
			}
		})
	}
}

// A successful embedding on another database must release the shared ERROR
// claim, even when that database did not have a retry row of its own.
func TestAutomaticEmbeddingGiveUpEpisodeResetsOnRecovery(t *testing.T) {
	log, logs, _ := simcOutageLogs(t)
	store := simcOutageStore(t, t.TempDir(), log, EmbeddingConfig{})
	citationCreateDatabase(t, store, "main_sessions")
	owner := newIndexService(context.Background(), store)
	t.Cleanup(func() { _ = owner.Close() })
	giveUp := func() {
		owner.mu.Lock()
		owner.autoRetry = map[string]*autoEmbedRetry{
			"main": {since: time.Now().Add(-autoEmbedRetryGiveUp)},
		}
		owner.mu.Unlock()
		owner.scheduleAutoRetry("main", "embedding_transport", true)
	}
	giveUp()
	owner.resetAutoRetry("main_sessions")
	giveUp()
	if got := simcCountLines(logs, simcRetryMsg, `"level":"ERROR"`, `"outcome":"gave_up"`); got != 2 {
		t.Fatalf("give-up ERRORs for two episodes with success in between = %d, want 2", got)
	}
}
