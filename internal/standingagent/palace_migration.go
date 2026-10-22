package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

// PalaceInstructionMigrationVersion is reserved for the additive reference
// columns. The original definition migration remains byte-for-byte unchanged.
const PalaceInstructionMigrationVersion = 61

func PalaceInstructionMigration() ledger.Migration {
	return ledger.Migration{
		Version: PalaceInstructionMigrationVersion,
		Name:    "standing-agent-palace-instruction-refs",
		SQL: []string{
			`ALTER TABLE standing_agent_definitions ADD COLUMN persona_ref_json TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE standing_agent_definitions ADD COLUMN role_ref_json TEXT NOT NULL DEFAULT ''`,
		},
	}
}
