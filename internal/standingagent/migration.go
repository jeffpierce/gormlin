package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

// The ledger is deleted. The three migration functions keep their names so
// callers compile until wave C removes them; they carry no SQL.
const MigrationVersion = 28

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "standing-agent-definitions"}
}
