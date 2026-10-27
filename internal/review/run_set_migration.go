package review

import "github.com/jeffpierce/gormlin/internal/ledger"

// RunSetMigration is retired with the ledger; see Migration.
func RunSetMigration() ledger.Migration {
	return ledger.Migration{Version: 101, Name: "review-run-set-origin"}
}
