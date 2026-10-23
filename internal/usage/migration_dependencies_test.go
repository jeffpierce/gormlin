package usage_test

// Usage's policy fixtures open a real ledger. The migration registry is
// process-wide, so these fixtures need every domain's schema step, not only
// the usage package's steps. Match the production composition order.

import (
	"github.com/jeffpierce/gormlin/internal/alerts"
	_ "github.com/jeffpierce/gormlin/internal/browser/library"
	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/conversation"
	_ "github.com/jeffpierce/gormlin/internal/credentialauthority"
	_ "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/hostmigrations"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	_ "github.com/jeffpierce/gormlin/internal/provideractivation"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/standingagent"
	"github.com/jeffpierce/gormlin/internal/teams"
)

func init() {
	hostmigrations.RegisterAll()
	for _, migration := range []ledger.Migration{
		conversation.ChildAdmissionMigration(),
		conversation.WakeAdmissionMigration(),
		conversation.WorkFrameMigration(),
		conversation.WorkDispatchMigration(),
		conversation.WorkAdmissionDecisionMigration(),
		conversation.ChildResultMigration(),
		conversation.ChildResultCaptureRefusalMigration(),
		conversation.WorkExecutionMigration(),
		conversation.ChildStopMigration(),
		modeldiscovery.Migration(),
		providerhost.ModelCommandMigration(),
		providerhost.EnrollmentCommandMigration(),
		teams.Migration(),
		review.Migration(),
		review.ActionsMigration(),
		alerts.Migration(),
		alerts.DeliveryMigration(),
		heartbeat.Migration(),
		conversation.WakeStopMigration(),
		teams.DeliveryMigration(),
		teams.ActivityMigration(),
		standingagent.PalaceInstructionMigration(),
		standingagent.Migration(),
		review.RevertStateMigration(),
		modeldiscovery.RouteMigration(),
		heartbeat.RouteModelMigration(),
		standingagent.SourceMigration(),
	} {
		ledger.Register(migration)
	}
}
