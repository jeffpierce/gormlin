package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	_ "modernc.org/sqlite"
)

// W1-JOIN RECONCILIATION: this file originally declared test-only stand-ins
// for Ledger, WriteTx, Migration, Register, and the open* constants because
// the sibling foundation leaves had not landed in the ledger-backup leaf's
// isolated workspace. Those declarations collided with the real open.go,
// tx.go, and migrate.go once integrated; the test now exercises the real
// package types directly.

func TestLedgerFoundationAndBackup(t *testing.T) {
	ctx := context.Background()
	db, identity := newBackupFixture(t)
	defer db.Close()

	t.Run("migration registers both version-one tables", func(t *testing.T) {
		migration, ok := findMigration(1)
		if !ok {
			t.Fatal("version 1 migration was not registered")
		}
		if migration.Name != "ledger-core" {
			t.Fatalf("migration name = %q, want ledger-core", migration.Name)
		}
		migrationDB, err := sql.Open(openSQLiteDriver, filepath.Join(t.TempDir(), "migration.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer migrationDB.Close()
		for _, statement := range migration.SQL {
			if _, err := migrationDB.ExecContext(ctx, statement); err != nil {
				t.Fatalf("apply %q: %v", statement, err)
			}
		}
		want := map[string][]string{
			"ledger_outbox":      {"outbox_id", "operation_id", "causal_ref", "kind", "payload_json", "payload_digest", "status", "lease_owner", "lease_expires_at", "attempt_count", "last_error_json", "far_side_receipt_ref", "created_at", "delivered_at"},
			"ledger_idempotency": {"scope", "key", "result_ref", "expires_at", "created_at"},
		}
		for table, columns := range want {
			got := tableColumns(t, migrationDB, table)
			if !reflect.DeepEqual(got, columns) {
				t.Fatalf("%s columns = %v, want %v", table, got, columns)
			}
		}
		t.Logf("migration version=%d name=%s tables=%v", migration.Version, migration.Name, want)
	})

	t.Run("idempotency is a first-writer fence", func(t *testing.T) {
		sqlTx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		tx := &WriteTx{tx: sqlTx}
		first, firstErr := (Idempotency{}).Register(ctx, tx, "message-send", "cmd-1")
		second, secondErr := (Idempotency{}).Register(ctx, tx, "message-send", "cmd-1")
		if firstErr != nil || secondErr != nil {
			_ = sqlTx.Rollback()
			t.Fatalf("register errors: first=%v second=%v", firstErr, secondErr)
		}
		if !first || second {
			_ = sqlTx.Rollback()
			t.Fatalf("first=%v second=%v, want true then false", first, second)
		}
		if err := sqlTx.Commit(); err != nil {
			t.Fatal(err)
		}
		t.Logf("scope=message-send key=cmd-1 first=%t second=%t", first, second)
	})

	t.Run("verified destination and manifest", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "ledger-backup.db")
		manifest, err := (&Ledger{db: db}).Backup(ctx, dest)
		if err != nil {
			t.Fatal(err)
		}
		manifestBytes, err := os.ReadFile(dest + ".manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		var sidecar BackupManifest
		if err := json.Unmarshal(manifestBytes, &sidecar); err != nil {
			t.Fatal(err)
		}
		if sidecar.LedgerIdentity != identity || sidecar != manifest {
			t.Fatalf("sidecar=%+v returned=%+v identity=%q", sidecar, manifest, identity)
		}
		if manifest.ApplicationID != openApplicationID || manifest.SchemaVersion != 1 ||
			manifest.IntegrityCheck != "ok" || manifest.PageCount < 1 || manifest.ByteCount < 1 || len(manifest.ContentDigest) != 64 {
			t.Fatalf("manifest readbacks = %+v", manifest)
		}
		destinationDB, err := sql.Open(openSQLiteDriver, dest)
		if err != nil {
			t.Fatal(err)
		}
		defer destinationDB.Close()
		var destinationGeneration int64
		if err := destinationDB.QueryRowContext(ctx, "PRAGMA data_version").Scan(&destinationGeneration); err != nil {
			t.Fatal(err)
		}
		if manifest.SourceGeneration != destinationGeneration {
			t.Fatalf("manifest source_generation=%d, destination data_version=%d", manifest.SourceGeneration, destinationGeneration)
		}
		t.Logf("backup file=%s identity=%s schema=%d pages=%d bytes=%d digest=%s", dest,
			manifest.LedgerIdentity, manifest.SchemaVersion, manifest.PageCount, manifest.ByteCount, manifest.ContentDigest)
	})

	t.Run("corrupted destination is typed and removed", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "corrupt-backup.db")
		previousHook := backupAfterVacuumIntoHook
		backupAfterVacuumIntoHook = func(path string) error { return os.Truncate(path, 1) }
		defer func() { backupAfterVacuumIntoHook = previousHook }()
		_, err := (&Ledger{db: db}).Backup(ctx, dest)
		var verifyErr *BackupVerifyError
		if !errors.As(err, &verifyErr) {
			t.Fatalf("error=%v, want *BackupVerifyError", err)
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("corrupt destination stat error=%v, want not-exist", statErr)
		}
		t.Logf("error=%T check=%s path=%s destination_removed=true", err, verifyErr.Check, verifyErr.Path)
	})
}

func newBackupFixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.db")
	db, err := sql.Open(openSQLiteDriver, path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	closeDB := func() { _ = db.Close() }
	t.Cleanup(closeDB)
	ctx := context.Background()
	for _, statement := range []string{
		"PRAGMA application_id = 0x47524D4C",
		"CREATE TABLE ledger_meta(key TEXT PRIMARY KEY, value TEXT)",
		"INSERT INTO ledger_meta(key, value) VALUES('ledger_identity', 'identity-fixture-1')",
		"PRAGMA user_version = 1",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("fixture %q: %v", statement, err)
		}
	}
	identity := "identity-fixture-1"
	migration, ok := findMigration(1)
	if !ok || len(migration.SQL) != 2 {
		t.Fatalf("version 1 migration = %+v", migration)
	}
	// The first subtest owns the direct schema witness; the fixture needs the
	// tables before the idempotency and backup subtests run.
	for _, statement := range migration.SQL {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("fixture migration: %v", err)
		}
	}
	return db, identity
}

// findMigration reads the real package registry populated by backup.go's
// init. ORDER DEPENDENCY: migrate_test.go clears that registry with
// resetMigrationsForTests and leaves it empty; this test relies on running
// first (backup_verify_test.go sorts before migrate_test.go), which holds for
// ordinary `go test` runs but not for -shuffle.
func findMigration(version int) (Migration, bool) {
	for _, migration := range registeredMigrations() {
		if migration.Version == version {
			return migration, true
		}
	}
	return Migration{}, false
}

func tableColumns(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			t.Fatal(err)
		}
		result = append(result, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}
