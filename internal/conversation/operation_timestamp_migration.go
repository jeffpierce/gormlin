package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const OperationTimestampMigrationVersion = 81

// This startup migration repairs only operations rows backed by an immutable
// dispatch intent. The ledger migration receipt records this one-time step.
func OperationTimestampMigration() ledger.Migration {
	return ledger.Migration{
		Version: OperationTimestampMigrationVersion,
		Name:    "conversation-operation-accepted-at-reconciliation",
		SQL: []string{`UPDATE operations
				SET accepted_at = (SELECT d.accepted_at FROM dispatch_intents d WHERE d.operation_id=operations.operation_id)
				WHERE accepted_at <> (SELECT d.accepted_at FROM dispatch_intents d WHERE d.operation_id=operations.operation_id)
				  AND EXISTS (SELECT 1 FROM dispatch_intents d WHERE d.operation_id=operations.operation_id)`},
	}
}
