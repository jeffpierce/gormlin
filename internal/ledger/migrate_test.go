package ledger

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

func TestMigrateRefusalsAndIdempotency(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{name: "ordered apply and no-op rerun", run: testOrderedApply},
		{name: "checksum mismatch applies nothing", run: testChecksumMismatch},
		{name: "registry gap applies nothing", run: testRegistryGap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetMigrationsForTests()
			t.Cleanup(resetMigrationsForTests)
			tt.run(t)
		})
	}
}

func testOrderedApply(t *testing.T) {
	registerTestMigrations(
		Migration{Version: 1, Name: "create-order", SQL: []string{
			`CREATE TABLE migration_order(step INTEGER NOT NULL)`,
			`INSERT INTO migration_order(step) VALUES (1)`,
		}},
		Migration{Version: 2, Name: "append-order", SQL: []string{
			`INSERT INTO migration_order(step) VALUES (2)`,
		}},
	)
	l := openMigrationTestLedger(t)
	ctx := context.Background()

	from, to, err := l.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if from != 0 || to != 2 {
		t.Fatalf("first migrate = (%d, %d), want (0, 2)", from, to)
	}
	var steps []int
	rows, err := l.db.QueryContext(ctx, `SELECT step FROM migration_order ORDER BY step`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var step int
		if err := rows.Scan(&step); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, step)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if got, want := len(steps), 2; got != want || steps[0] != 1 || steps[1] != 2 {
		t.Fatalf("ordered rows = %v, want [1 2]", steps)
	}
	var migrationRows, userVersion int
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger_migrations`).Scan(&migrationRows); err != nil {
		t.Fatal(err)
	}
	if err := l.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if migrationRows != 2 || userVersion != 2 {
		t.Fatalf("migration rows/user_version = (%d, %d), want (2, 2)", migrationRows, userVersion)
	}

	from, to, err = l.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if from != 2 || to != 2 {
		t.Fatalf("second migrate = (%d, %d), want (2, 2)", from, to)
	}
	t.Logf("ordered apply receipt: from=%d to=%d rows=%d user_version=%d steps=%v", from, to, migrationRows, userVersion, steps)
}

func testChecksumMismatch(t *testing.T) {
	registerTestMigrations(
		Migration{Version: 1, Name: "create-checksum", SQL: []string{
			`CREATE TABLE checksum_guard(value INTEGER NOT NULL)`,
		}},
		Migration{Version: 2, Name: "pending-checksum", SQL: []string{
			`CREATE TABLE checksum_pending(value INTEGER NOT NULL)`,
		}},
	)
	l := openMigrationTestLedger(t)
	ctx := context.Background()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	Register(Migration{Version: 3, Name: "should-not-run", SQL: []string{
		`CREATE TABLE checksum_should_not_run(value INTEGER NOT NULL)`,
	}})
	if _, err := l.db.ExecContext(ctx,
		`UPDATE ledger_migrations SET checksum = 'tampered' WHERE version = 1`); err != nil {
		t.Fatal(err)
	}

	from, to, err := l.Migrate(ctx)
	var mismatch *ChecksumMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("checksum error = %v, want *ChecksumMismatchError", err)
	}
	if mismatch.Version != 1 || mismatch.Name != "create-checksum" {
		t.Fatalf("checksum error identity = (%d, %q), want (1, %q)", mismatch.Version, mismatch.Name, "create-checksum")
	}
	if from != 2 || to != 2 {
		t.Fatalf("checksum migrate = (%d, %d), want (2, 2)", from, to)
	}
	var rows, userVersion int
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger_migrations`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err := l.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || userVersion != 2 {
		t.Fatalf("checksum refusal changed rows/user_version = (%d, %d), want (2, 2)", rows, userVersion)
	}
	var pendingTables int
	if err := l.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'checksum_should_not_run'`).Scan(&pendingTables); err != nil {
		t.Fatal(err)
	}
	if pendingTables != 0 {
		t.Fatalf("checksum refusal created pending table: count=%d", pendingTables)
	}
	t.Logf("checksum refusal receipt: error=%T version=%d rows=%d user_version=%d", err, mismatch.Version, rows, userVersion)
}

func testRegistryGap(t *testing.T) {
	Register(Migration{Version: 1, Name: "gap-one", SQL: []string{
		`CREATE TABLE gap_one(value INTEGER NOT NULL)`,
	}})
	Register(Migration{Version: 3, Name: "gap-three", SQL: []string{
		`CREATE TABLE gap_three(value INTEGER NOT NULL)`,
	}})
	l := openMigrationTestLedger(t)
	ctx := context.Background()

	from, to, err := l.Migrate(ctx)
	var gap *MigrationGapError
	if !errors.As(err, &gap) {
		t.Fatalf("gap error = %v, want *MigrationGapError", err)
	}
	if gap.Version != 2 {
		t.Fatalf("gap version = %d, want 2", gap.Version)
	}
	if from != 0 || to != 0 {
		t.Fatalf("gap migrate = (%d, %d), want (0, 0)", from, to)
	}
	var rows, userVersion, created int
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger_migrations`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err := l.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if err := l.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'gap_one'`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || userVersion != 0 || created != 0 {
		t.Fatalf("gap refusal changed rows/user_version/table = (%d, %d, %d), want (0, 0, 0)", rows, userVersion, created)
	}
	t.Logf("gap refusal receipt: error=%T missing_version=%d rows=%d user_version=%d", err, gap.Version, rows, userVersion)
}

func registerTestMigrations(items ...Migration) {
	for _, item := range items {
		Register(item)
	}
}

func openMigrationTestLedger(t *testing.T) *Ledger {
	t.Helper()
	l, err := Open(context.Background(), filepath.Join(t.TempDir(), "ledger.db"),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}
