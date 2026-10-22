package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Migration is one ordered schema step. SQL is kept as statements, rather
// than callbacks, so the step has a stable checksum before it is applied.
type Migration struct {
	Version int
	Name    string
	SQL     []string
}

var migrationRegistry = struct {
	sync.RWMutex
	items []Migration
}{}

// Register adds a migration to the process-wide ordered registry. Versions
// are global across domains; duplicate versions are programming errors.
func Register(m Migration) {
	if m.Version <= 0 {
		panic(fmt.Sprintf("ledger: migration version must be positive: %d (%s)", m.Version, m.Name))
	}
	m.SQL = append([]string(nil), m.SQL...)

	migrationRegistry.Lock()
	defer migrationRegistry.Unlock()
	for _, existing := range migrationRegistry.items {
		if existing.Version == m.Version {
			panic(fmt.Sprintf("ledger: duplicate migration version %d: %q and %q",
				m.Version, existing.Name, m.Name))
		}
	}
	migrationRegistry.items = append(migrationRegistry.items, m)
}

// resetMigrationsForTests clears the package registry. Tests use it to avoid
// sharing init-registered migrations between independent temporary ledgers.
func resetMigrationsForTests() {
	migrationRegistry.Lock()
	migrationRegistry.items = nil
	migrationRegistry.Unlock()
}

func registeredMigrations() []Migration {
	migrationRegistry.RLock()
	defer migrationRegistry.RUnlock()
	items := make([]Migration, len(migrationRegistry.items))
	copy(items, migrationRegistry.items)
	for i := range items {
		items[i].SQL = append([]string(nil), items[i].SQL...)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Version < items[j].Version })
	return items
}

// ChecksumMismatchError reports an applied step whose stored checksum no
// longer matches the migration embedded in the binary.
type ChecksumMismatchError struct {
	Version int
	Name    string
}

func (e *ChecksumMismatchError) Error() string {
	if e == nil {
		return "ledger: migration checksum mismatch"
	}
	return fmt.Sprintf("ledger: migration %d (%q) checksum mismatch", e.Version, e.Name)
}

// MigrationGapError reports a missing version in the global sequence. Version
// is the first missing value; MaxVersion is the sequence's observed upper end.
type MigrationGapError struct {
	Version    int
	MaxVersion int
}

func (e *MigrationGapError) Error() string {
	if e == nil {
		return "ledger: migration version gap"
	}
	return fmt.Sprintf("ledger: migration version gap at %d (max %d)", e.Version, e.MaxVersion)
}

// MigrationOrderError reports an applied row that is not known to this
// binary. Such a row cannot be safely checksummed or replayed in order.
type MigrationOrderError struct {
	Version int
	Name    string
}

func (e *MigrationOrderError) Error() string {
	if e == nil {
		return "ledger: unknown applied migration"
	}
	return fmt.Sprintf("ledger: applied migration %d (%q) is not registered", e.Version, e.Name)
}

type appliedMigration struct {
	version  int
	name     string
	checksum string
}

// Migrate brings the ledger to the highest registered version. Each pending
// step owns one BEGIN IMMEDIATE transaction through BeginWrite; its schema,
// ledger_migrations row, and user_version update commit together.
func (l *Ledger) Migrate(ctx context.Context) (from, to int, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if l == nil || l.db == nil {
		return 0, 0, fmt.Errorf("ledger: migrate on nil ledger")
	}
	if _, err := l.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ledger_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		checksum TEXT NOT NULL,
		applied_at TEXT NOT NULL,
		duration_ms INTEGER NOT NULL
	)`); err != nil {
		return 0, 0, fmt.Errorf("ledger: create migration table: %w", err)
	}

	items := registeredMigrations()
	registry := make(map[int]Migration, len(items))
	for _, item := range items {
		registry[item.Version] = item
	}
	applied, err := readAppliedMigrations(ctx, l.db)
	if err != nil {
		return 0, 0, fmt.Errorf("ledger: read applied migrations: %w", err)
	}
	if len(applied) > 0 {
		from = applied[len(applied)-1].version
		to = from
	}

	// Complete all refusal checks before opening a pending write transaction.
	// A changed checksum therefore cannot be hidden by an earlier migration.
	for _, row := range applied {
		item, ok := registry[row.version]
		if !ok {
			return from, to, &MigrationOrderError{Version: row.version, Name: row.name}
		}
		if row.checksum != migrationChecksum(item) {
			return from, to, &ChecksumMismatchError{Version: item.Version, Name: item.Name}
		}
	}
	if err := validateMigrationRegistry(items); err != nil {
		return from, to, err
	}
	if err := validateAppliedOrder(applied); err != nil {
		return from, to, err
	}

	appliedVersions := make(map[int]struct{}, len(applied))
	for _, row := range applied {
		appliedVersions[row.version] = struct{}{}
	}
	for _, item := range items {
		if _, ok := appliedVersions[item.Version]; ok {
			continue
		}

		started := time.Now()
		tx, beginErr := l.BeginWrite(ctx)
		if beginErr != nil {
			return from, to, fmt.Errorf("ledger: begin migration %d (%q): %w", item.Version, item.Name, beginErr)
		}
		if tx == nil {
			return from, to, fmt.Errorf("ledger: begin migration %d (%q): nil transaction", item.Version, item.Name)
		}
		for _, statement := range item.SQL {
			if _, execErr := tx.Exec(ctx, statement); execErr != nil {
				_ = tx.Rollback()
				return from, to, fmt.Errorf("ledger: migration %d (%q) statement: %w", item.Version, item.Name, execErr)
			}
		}
		durationMS := time.Since(started).Milliseconds()
		if _, execErr := tx.Exec(ctx,
			`INSERT INTO ledger_migrations(version, name, checksum, applied_at, duration_ms) VALUES (?, ?, ?, ?, ?)`,
			item.Version, item.Name, migrationChecksum(item), time.Now().UTC().Format(time.RFC3339Nano), durationMS); execErr != nil {
			_ = tx.Rollback()
			return from, to, fmt.Errorf("ledger: record migration %d (%q): %w", item.Version, item.Name, execErr)
		}
		if _, execErr := tx.Exec(ctx, "PRAGMA user_version = "+strconv.Itoa(item.Version)); execErr != nil {
			_ = tx.Rollback()
			return from, to, fmt.Errorf("ledger: set user_version %d for migration %q: %w", item.Version, item.Name, execErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return from, to, fmt.Errorf("ledger: commit migration %d (%q): %w", item.Version, item.Name, commitErr)
		}
		to = item.Version
		appliedVersions[item.Version] = struct{}{}
		durationMS = time.Since(started).Milliseconds()
		slog.Default().Info("ledger migration applied", "module", "ledger", "receipt", true,
			"version", item.Version, "name", item.Name, "duration_ms", durationMS)
	}

	slog.Default().Info("ledger migration receipt", "module", "ledger", "receipt", true,
		"from", from, "to", to)
	return from, to, nil
}

func readAppliedMigrations(ctx context.Context, db *sql.DB) ([]appliedMigration, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT version, name, checksum FROM ledger_migrations ORDER BY version ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var applied []appliedMigration
	for rows.Next() {
		var row appliedMigration
		if err := rows.Scan(&row.version, &row.name, &row.checksum); err != nil {
			return nil, err
		}
		applied = append(applied, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return applied, nil
}

func validateMigrationRegistry(items []Migration) error {
	if len(items) == 0 {
		return nil
	}
	for i, item := range items {
		expected := i + 1
		if item.Version != expected {
			return &MigrationGapError{Version: expected, MaxVersion: items[len(items)-1].Version}
		}
	}
	return nil
}

func validateAppliedOrder(applied []appliedMigration) error {
	if len(applied) == 0 {
		return nil
	}
	maxVersion := applied[len(applied)-1].version
	for i, row := range applied {
		expected := i + 1
		if row.version != expected {
			return &MigrationGapError{Version: expected, MaxVersion: maxVersion}
		}
	}
	return nil
}

func migrationChecksum(m Migration) string {
	parts := make([]string, 0, 2+len(m.SQL))
	parts = append(parts, strconv.Itoa(m.Version), m.Name)
	parts = append(parts, m.SQL...)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}
