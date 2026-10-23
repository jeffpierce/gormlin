package ownership_test

// The ledger's migration sequence is global across domains and must be
// contiguous, so a package test that opens a real ledger has to pull in every
// domain's steps, not only its own. The self-registering domains come in as
// blank imports; the domains that expose their step as a constructor are
// registered here exactly once, mirroring
// internal/conversation/migration_dependencies_test.go.

import (
	"github.com/jeffpierce/gormlin/internal/alerts"
	_ "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/conversation"
	_ "github.com/jeffpierce/gormlin/internal/credentialauthority"
	_ "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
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
		conversation.WakeStopMigration(),
		teams.DeliveryMigration(),
		teams.ActivityMigration(),
		standingagent.PalaceInstructionMigration(),
		standingagent.Migration(),
		heartbeat.RouteModelMigration(),
		standingagent.SourceMigration(),
	} {
		ledger.Register(migration)
	}
}
