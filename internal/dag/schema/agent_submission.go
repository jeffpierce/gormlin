// Package schema exposes host-owned Jobs schema steps without importing the
// DAG runtime or advancing a subset consumer's migration registry on import.
package schema

import "github.com/jeffpierce/gormlin/internal/ledger"

func AgentSubmissionMigration() ledger.Migration {
	return ledger.Migration{Version: 96, Name: "jobs-system-agent-submission", SQL: []string{
		// Preserve existing attachment references, making only this optional
		// presentation coordinate nullable. Agent operations need no GUI tab.
		`ALTER TABLE dag_runs ADD COLUMN optional_attachment_id TEXT NULL REFERENCES conversation_attachments(attachment_id)`,
		`UPDATE dag_runs SET optional_attachment_id=attachment_id`,
		`ALTER TABLE dag_runs DROP COLUMN attachment_id`,
		`ALTER TABLE dag_runs RENAME COLUMN optional_attachment_id TO attachment_id`,
		`ALTER TABLE dag_runs ADD COLUMN caller_operation_id TEXT NULL REFERENCES dispatch_intents(operation_id)`,
		`ALTER TABLE dag_runs ADD COLUMN caller_tool_call_id TEXT NULL`,
		`ALTER TABLE dag_runs ADD COLUMN caller_request_digest TEXT NULL`,
	}}
}
