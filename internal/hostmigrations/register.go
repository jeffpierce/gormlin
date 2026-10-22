package hostmigrations

import (
	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/conversation"
	dagschema "github.com/jeffpierce/gormlin/internal/dag/schema"
	"github.com/jeffpierce/gormlin/internal/goalefficiency"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
)

// RegisterAll adds the host-owned migrations after the shared catalog's
// through-71 migrations. These are the same SQL-bearing values used by the
// packaged host and schema-complete tests.
func RegisterAll() {
	for _, migration := range []ledger.Migration{
		computeruse.Migration(),
		computeruse.CleanupIntentMigration(),
		conversation.ContextCheckpointMigration(),
		conversation.ContextRolloverMigration(),
		conversation.NativeContextCheckpointMigration(),
		conversation.WorkContinuationMigration(),
		conversation.WorkOperatorStopMigration(),
		conversation.NativeContextCompactionIntentMigration(),
		conversation.WorkingTurnSourceFrameMigration(),
		conversation.OperationTimestampMigration(),
		conversation.TitleProvenanceMigration(),
		goals.Migration(),
		pricing.Migration(),
		goals.AccountingMigration(),
		subscriptioncomparison.Migration(),
		goalefficiency.Migration(),
		goals.RecoveryMigration(),
		conversation.DiscordMessagingMigration(),
		conversation.DiscordAdminConfigMigration(),
		conversation.DiscordDeliveryRetryMigration(),
		conversation.WindowConversationStateMigration(),
		conversation.DiscordThreadRoutingMigration(),
		alerts.DiscordDeliveryMigration(),
		goals.AttributionRepairMigration(),
		dagschema.AgentSubmissionMigration(),
		goals.SelectionLineageMigration(),
		goals.DAGGoalSourceMigration(),
		dagschema.WorkspaceMigration(),
	} {
		ledger.Register(migration)
	}
}
