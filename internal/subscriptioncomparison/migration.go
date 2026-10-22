package subscriptioncomparison

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 86

// Migration is registered by the host with the other durable authorities.
func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "subscription-charge-evidence", SQL: []string{
		`CREATE TABLE subscription_charge_evidence (
		 evidence_id TEXT PRIMARY KEY, command_id TEXT NOT NULL,
		 recorded_by_principal TEXT NOT NULL, account_id TEXT NOT NULL,
		 vendor_id TEXT NOT NULL, period_start_ns INTEGER NOT NULL,
		 period_end_ns INTEGER NOT NULL, recorded_ns INTEGER NOT NULL,
		 supersedes_evidence_id TEXT NOT NULL DEFAULT '',
		 amount TEXT NOT NULL, currency TEXT NOT NULL, evidence_source TEXT NOT NULL,
		 evidence_json TEXT NOT NULL,
		 UNIQUE(recorded_by_principal,command_id)
		)`,
		`CREATE INDEX subscription_charge_scope ON subscription_charge_evidence(account_id,vendor_id,period_start_ns,period_end_ns,recorded_ns DESC,evidence_id DESC)`,
		`CREATE INDEX subscription_charge_supersedes ON subscription_charge_evidence(supersedes_evidence_id) WHERE supersedes_evidence_id<>''`,
	}}
}
