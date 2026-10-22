package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const RecoveryMigrationVersion = 88

func RecoveryMigration() ledger.Migration {
	return ledger.Migration{Version: RecoveryMigrationVersion, Name: "goal-continuation-recovery-observations", SQL: []string{
		`CREATE TABLE goal_continuation_recovery_observations (observation_key TEXT PRIMARY KEY, decision_id TEXT NOT NULL REFERENCES goal_continuation_decisions(decision_id), observed_at TEXT NOT NULL, observation_json TEXT NOT NULL)`,
		`CREATE INDEX goal_continuation_recovery_by_decision ON goal_continuation_recovery_observations(decision_id,observed_at,observation_key)`,
	}}
}
