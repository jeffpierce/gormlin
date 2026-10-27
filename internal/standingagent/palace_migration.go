package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

const PalaceInstructionMigrationVersion = 61

func PalaceInstructionMigration() ledger.Migration {
	return ledger.Migration{Version: PalaceInstructionMigrationVersion, Name: "standing-agent-palace-instruction-refs"}
}
