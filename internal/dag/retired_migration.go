package dag

import "github.com/jeffpierce/gormlin/internal/ledger"

// LogOutcomeMigration is retired and carries no SQL. It remains, empty, only
// so cmd/gormlin still compiles until wave C removes its registration.
func LogOutcomeMigration() ledger.Migration {
	return ledger.Migration{Version: 103, Name: "dag-log-observed-outcome"}
}
