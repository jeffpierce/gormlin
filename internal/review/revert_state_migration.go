package review

import "github.com/jeffpierce/gormlin/internal/ledger"

// RevertStateMigrationVersion is kept for callers that name the step.
const RevertStateMigrationVersion = 63

// RevertStateMigration is retired with the ledger; see Migration.
func RevertStateMigration() ledger.Migration {
	return ledger.Migration{Version: RevertStateMigrationVersion, Name: "review-revert-states"}
}
