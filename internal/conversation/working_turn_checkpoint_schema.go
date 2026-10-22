package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// NULL means historical assistant coverage was not recorded. Never infer an
// exact text cutoff for those rows from content or wall-clock timestamps.
func WorkingTurnSourceFrameMigration() ledger.Migration {
	return ledger.Migration{Version: 80, Name: "working-turn-source-frame-checkpoint", SQL: []string{
		`ALTER TABLE live_control_working_turns ADD COLUMN source_frame_sequence INTEGER NULL CHECK(source_frame_sequence IS NULL OR source_frame_sequence>=0)`,
	}}
}
