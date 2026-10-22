package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const SelectionLineageMigrationVersion = 97

// SelectionLineageMigration persists exact ancestry for delegated operations
// that are intentionally not attributed to a goal.
func SelectionLineageMigration() ledger.Migration {
	return ledger.Migration{Version: SelectionLineageMigrationVersion, Name: "goal-operation-selection-lineage", SQL: []string{
		`CREATE TABLE goal_operation_selection_origins (operation_id TEXT PRIMARY KEY REFERENCES goal_operation_selections(operation_id), parent_operation_id TEXT NOT NULL, work_origin_id TEXT NOT NULL, captured_at TEXT NOT NULL)`,
	}}
}
