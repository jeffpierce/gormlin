package schema

import "github.com/jeffpierce/gormlin/internal/ledger"

func WorkspaceMigration() ledger.Migration {
	return ledger.Migration{Version: 99, Name: "jobs-run-workspace", SQL: []string{
		// No backfill: historical run workspaces were not recorded.
		`ALTER TABLE dag_runs ADD COLUMN workspace_json TEXT NULL`,
	}}
}
