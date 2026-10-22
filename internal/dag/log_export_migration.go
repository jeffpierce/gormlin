package dag

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 62, Name: "dag-transition-log-exports", SQL: []string{
		`CREATE TABLE dag_log_exports (
        command_id TEXT NOT NULL,
        principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
        run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE,
        command_digest TEXT NOT NULL,
        receipt_id TEXT NOT NULL UNIQUE,
        run_revision INTEGER NOT NULL,
        created_at TEXT NOT NULL,
        first_sequence INTEGER NOT NULL,
        last_sequence INTEGER NOT NULL,
        entry_count INTEGER NOT NULL,
        pruned_through INTEGER NOT NULL,
        digest TEXT NOT NULL,
        size INTEGER NOT NULL,
        media_type TEXT NOT NULL,
        uri TEXT NOT NULL,
        path TEXT NOT NULL,
        PRIMARY KEY(principal_id,command_id)
    )`,
		`CREATE INDEX dag_log_exports_run ON dag_log_exports(principal_id,run_id,created_at DESC)`,
	}})
}
