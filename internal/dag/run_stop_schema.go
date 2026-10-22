package dag

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() { ledger.Register(runStopMigration()) }

func runStopMigration() ledger.Migration {
	return ledger.Migration{Version: 37, Name: "dag-run-stop-fence", SQL: []string{
		`ALTER TABLE dag_runs ADD COLUMN stop_requested INTEGER NOT NULL DEFAULT 0 CHECK(stop_requested IN(0,1))`,
		`ALTER TABLE dag_runs ADD COLUMN stop_command_id TEXT NULL`,
		`ALTER TABLE dag_logs ADD COLUMN command_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE dag_logs ADD COLUMN receipt_id TEXT NOT NULL DEFAULT ''`,
	}}
}
