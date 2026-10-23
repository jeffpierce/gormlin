package conversation_test

import (
	"github.com/jeffpierce/gormlin/internal/alerts"
	_ "github.com/jeffpierce/gormlin/internal/browser/library"
	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/conversation"
	_ "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/hostmigrations"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	_ "github.com/jeffpierce/gormlin/internal/provideractivation"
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
		modeldiscovery.RouteMigration(),
		providerhost.ModelCommandMigration(),
		providerhost.EnrollmentCommandMigration(),
		teams.Migration(),
		review.Migration(),
		review.ActionsMigration(),
		review.RevertStateMigration(),
		alerts.Migration(),
		alerts.DeliveryMigration(),
		heartbeat.Migration(),
		heartbeat.RouteModelMigration(),
		conversation.WakeStopMigration(),
		teams.DeliveryMigration(),
		teams.ActivityMigration(),
		standingagent.PalaceInstructionMigration(),
		standingagent.Migration(),
		standingagent.SourceMigration(),
	} {
		ledger.Register(migration)
	}
}
