package goals

import "github.com/jeffpierce/gormlin/internal/ledger"

const AttributionRepairMigrationVersion = 95

func AttributionRepairMigration() ledger.Migration {
	return ledger.Migration{Version: AttributionRepairMigrationVersion, Name: "goal-usage-attribution-repair-provenance", SQL: []string{
		`CREATE TABLE goal_usage_attribution_repairs (observation_key TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals(goal_id), work_origin_id TEXT NOT NULL, attempt_id TEXT NOT NULL, disposition TEXT NOT NULL, observed_at TEXT NOT NULL, observation_json TEXT NOT NULL)`,
		`CREATE INDEX goal_usage_attribution_repairs_by_goal ON goal_usage_attribution_repairs(goal_id,observed_at,observation_key)`,
	}}
}
