package computeruse

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

type cleanupRecoveryBackend struct {
	request  Request
	response Response
}

func (b *cleanupRecoveryBackend) Execute(_ context.Context, req Request) (Response, error) {
	b.request = req
	return b.response, nil
}
func (*cleanupRecoveryBackend) Close() error { return nil }

func openCleanupTestLedger(t *testing.T, path string) *ledger.Ledger {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := ledger.Open(context.Background(), path, log)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{Migration(), CleanupIntentMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(context.Background(), statement); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRestartRetriesDurableExactCleanupUntilConfirmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "computer-use.db")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := openCleanupTestLedger(t, path)
	state := State{SchemaVersion: Schema, Supported: true, SessionID: "session-crash", Generation: 4,
		Status: "active", Mode: "automation", Action: "key", Owner: Owner{OperationID: "operation"}}
	seed, err := New(db, &cleanupRecoveryBackend{}, &lifecycleProbe{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if err = seed.record("session_started", state, Response{}, 0); err != nil {
		t.Fatal(err)
	}
	if err = seed.prepareCleanup(state, Request{Action: "key", Key: "CTRL+A"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	failed := &cleanupRecoveryBackend{response: Response{Cause: "worker_interrupted", EffectPossible: true}}
	db = openCleanupLedgerWithoutMigrations(t, path, log)
	recovered, err := New(db, failed, &lifecycleProbe{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if failed.request.Action != "release_input" || failed.request.ReleaseAction != "key" || failed.request.Key != "CTRL+A" {
		t.Fatalf("restart did not replay exact bounded cleanup recipe: %+v", failed.request)
	}
	if got := recovered.Status(); got.Status != "failed" || got.Reason != "restart_cleanup_unconfirmed" {
		t.Fatalf("unconfirmed recovery status=%+v", got)
	}
	assertCleanupIntentCount(t, db, 1)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openCleanupLedgerWithoutMigrations(t, path, log)
	defer db.Close()
	confirmed := &cleanupRecoveryBackend{response: Response{OK: true}}
	final, err := New(db, confirmed, &lifecycleProbe{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if got := final.Status(); got.Status != "stopped" || got.Generation != 4 {
		t.Fatalf("confirmed recovery status=%+v", got)
	}
	if confirmed.request.Action != "release_input" || confirmed.request.ReleaseAction != "key" || confirmed.request.Key != "CTRL+A" {
		t.Fatalf("retry changed cleanup recipe: %+v", confirmed.request)
	}
	assertCleanupIntentCount(t, db, 0)
}

func openCleanupLedgerWithoutMigrations(t *testing.T, path string, log *slog.Logger) *ledger.Ledger {
	t.Helper()
	db, err := ledger.Open(context.Background(), path, log)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func assertCleanupIntentCount(t *testing.T, db *ledger.Ledger, want int) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var got int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM computer_use_cleanup_intents`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("cleanup intents=%d, want %d", got, want)
	}
}
