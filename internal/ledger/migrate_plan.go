package ledger

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// MigrationPlan is the read-only view of what Migrate would do, taken before
// anything is applied. Boot reads it so a pending upgrade of an existing
// ledger can be fenced by a verified copy first (contract §9-§10).
type MigrationPlan struct {
	// From is the highest applied version; 0 means the file never migrated.
	From int
	// Target is the highest version registered in this binary.
	Target int
	// Pending lists registered versions that are not applied yet.
	Pending []int
	// Unknown lists applied versions this binary does not register: the file
	// was upgraded by a newer build. Migrate refuses such a file.
	Unknown []int
	// Refusal is set when Migrate would refuse the file before running any
	// step for another reason (a changed step, a gap). Boot explains it and
	// takes no copy, because nothing would change.
	Refusal *MigrationRefusal
}

// MigrationRefusal names the check Migrate would refuse on.
type MigrationRefusal struct {
	// Check is checksum_mismatch (an applied step differs from this build's
	// step of the same number), applied_gap (the file's applied steps skip a
	// number) or registry_gap (this build's own steps skip a number).
	Check   string
	Version int
	Name    string
	Err     error
}

func (r *MigrationRefusal) Error() string { return r.Err.Error() }
func (r *MigrationRefusal) Unwrap() error { return r.Err }

// HasPending reports whether Migrate would change the schema.
func (p MigrationPlan) HasPending() bool { return len(p.Pending) > 0 }

// UpgradesExisting reports whether Migrate would change a ledger that already
// holds migrated state (a fresh file has nothing to protect).
func (p MigrationPlan) UpgradesExisting() bool { return p.From > 0 && p.HasPending() }

// PlanMigrations reads the applied rows and the registry without writing. It
// does not create ledger_migrations; a file without that table plans from 0.
func (l *Ledger) PlanMigrations(ctx context.Context) (MigrationPlan, error) {
	var plan MigrationPlan
	if l == nil || l.db == nil {
		return plan, errors.New("ledger: plan migrations on nil ledger")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var tables int
	if err := l.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='ledger_migrations'`).Scan(&tables); err != nil {
		return plan, fmt.Errorf("ledger: inspect migration table: %w", err)
	}
	applied := make(map[int]bool)
	var rows []appliedMigration
	if tables > 0 {
		var err error
		rows, err = readAppliedMigrations(ctx, l.db)
		if err != nil {
			return plan, fmt.Errorf("ledger: read applied migrations: %w", err)
		}
		for _, row := range rows {
			applied[row.version] = true
			if row.version > plan.From {
				plan.From = row.version
			}
		}
	}
	registered := make(map[int]bool)
	for _, item := range registeredMigrations() {
		registered[item.Version] = true
		if item.Version > plan.Target {
			plan.Target = item.Version
		}
		if !applied[item.Version] {
			plan.Pending = append(plan.Pending, item.Version)
		}
	}
	for version := range applied {
		if !registered[version] {
			plan.Unknown = append(plan.Unknown, version)
		}
	}
	sort.Ints(plan.Pending)
	sort.Ints(plan.Unknown)
	plan.Refusal = planRefusal(rows)
	return plan, nil
}

// planRefusal runs Migrate's own pre-step checks, in Migrate's order.
func planRefusal(applied []appliedMigration) *MigrationRefusal {
	items := registeredMigrations()
	registry := make(map[int]Migration, len(items))
	for _, item := range items {
		registry[item.Version] = item
	}
	for _, row := range applied {
		item, ok := registry[row.version]
		if ok && row.checksum != migrationChecksum(item) {
			return &MigrationRefusal{Check: "checksum_mismatch", Version: item.Version, Name: item.Name,
				Err: &ChecksumMismatchError{Version: item.Version, Name: item.Name}}
		}
	}
	if err := validateMigrationRegistry(items); err != nil {
		var gap *MigrationGapError
		if errors.As(err, &gap) {
			return &MigrationRefusal{Check: "registry_gap", Version: gap.Version, Err: err}
		}
		return &MigrationRefusal{Check: "registry_gap", Err: err}
	}
	if err := validateAppliedOrder(applied); err != nil {
		var gap *MigrationGapError
		if errors.As(err, &gap) {
			return &MigrationRefusal{Check: "applied_gap", Version: gap.Version, Err: err}
		}
		return &MigrationRefusal{Check: "applied_gap", Err: err}
	}
	return nil
}

// MaxRegisteredVersion is the newest schema version this binary can open.
func MaxRegisteredVersion() int {
	items := registeredMigrations()
	if len(items) == 0 {
		return 0
	}
	return items[len(items)-1].Version
}
