package review

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 43

// Migration is retired with the ledger: review state lives in per-run files
// (book.go). The empty step stays only for cmd/gormlin until wave C removes it.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "whole-change-review"}
}
