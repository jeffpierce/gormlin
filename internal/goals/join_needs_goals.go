package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

// Wave C deletes this file together with internal/hostmigrations/register.go's
// calls to these functions. Goals no longer keep any table in the ledger, so
// each stub only holds its version number in the ledger's contiguous
// migration sequence and creates nothing.

func retired(version int, name string) ledger.Migration {
	return ledger.Migration{Version: version, Name: name + "-retired", SQL: []string{`SELECT 1`}}
}

func Migration() ledger.Migration           { return retired(83, "persistent-autonomous-goals") }
func AccountingMigration() ledger.Migration { return retired(85, "goal-completion-accounting") }
func RecoveryMigration() ledger.Migration {
	return retired(88, "goal-continuation-recovery-observations")
}
func AttributionRepairMigration() ledger.Migration {
	return retired(95, "goal-usage-attribution-repair-provenance")
}
func SelectionLineageMigration() ledger.Migration {
	return retired(97, "goal-operation-selection-lineage")
}
func DAGGoalSourceMigration() ledger.Migration { return retired(98, "goal-operation-dag-source") }
