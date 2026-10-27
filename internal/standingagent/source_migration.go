package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

const SourceMigrationVersion = 66

func SourceMigration() ledger.Migration {
	return ledger.Migration{Version: SourceMigrationVersion, Name: "standing-agent-palace-sources"}
}
