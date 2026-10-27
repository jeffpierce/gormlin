package review

import "github.com/jeffpierce/gormlin/internal/ledger"

// ActionsMigration is retired with the ledger; see Migration.
func ActionsMigration() ledger.Migration {
	return ledger.Migration{Version: 45, Name: "review-actions-and-landing-tasks"}
}
