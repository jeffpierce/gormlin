// Package schema once held the Jobs SQL migrations. The ledger is deleted and
// a DAG run is a jobs/<id>.json file now. These two functions remain, empty,
// only so hosts that still register them compile until wave C removes the
// callers and this package.
package schema

import "github.com/jeffpierce/gormlin/internal/ledger"

// AgentSubmissionMigration is retired: it carries no SQL.
func AgentSubmissionMigration() ledger.Migration {
	return ledger.Migration{Version: 96, Name: "jobs-system-agent-submission"}
}

// WorkspaceMigration is retired: it carries no SQL.
func WorkspaceMigration() ledger.Migration {
	return ledger.Migration{Version: 99, Name: "jobs-run-workspace"}
}
