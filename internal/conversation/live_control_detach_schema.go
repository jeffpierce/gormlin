package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const LiveControlDetachMigrationVersion = 36

var liveControlDetachMigrationSQL = []string{
	`ALTER TABLE live_control_commands ADD COLUMN waiter_json TEXT NULL`,
}

func init() {
	ledger.Register(ledger.Migration{Version: LiveControlDetachMigrationVersion, Name: "live-control-foreground-waiter", SQL: liveControlDetachMigrationSQL})
}
