package teams

import "github.com/jeffpierce/gormlin/internal/ledger"

// DeliveryMigration adds the immutable conversation-work linkage needed to
// reconcile a Teams delivery from the real wake/execution authorities.
const DeliveryMigrationVersion = 58

func DeliveryMigration() ledger.Migration {
	return ledger.Migration{Version: DeliveryMigrationVersion, Name: "teams-delivery-work-link", SQL: []string{
		`ALTER TABLE teams_deliveries ADD COLUMN work_origin_id TEXT NULL REFERENCES work_origins(work_origin_id)`,
		`ALTER TABLE teams_deliveries ADD COLUMN enrollment_sequence INTEGER NULL`,
		`ALTER TABLE teams_deliveries ADD COLUMN producer_revision INTEGER NULL`,
		`CREATE UNIQUE INDEX teams_deliveries_work_origin_idx ON teams_deliveries(work_origin_id) WHERE work_origin_id IS NOT NULL`,
	}}
}
