package dag

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/billing"
	_ "github.com/jeffpierce/gormlin/internal/browser/library"
	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/hostmigrations"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	_ "github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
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
		// 104-110: the child-source readers now consult capture refusals (110),
		// so these tests need the same contiguous chain production has.
		conversation.PolicyParkMigration(),
		conversation.PolicyRulingMigration(),
		conversation.MoneyPolicyMigration(),
		billing.Migration(),
		conversation.TranscriptFileMigration(),
		conversation.JournalRetentionMigration(),
		conversation.ChildResultCaptureRefusalMigration(),
	} {
		ledger.Register(migration)
	}
}

func TestCreateDAGPersistsAndReplaysExactly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "dag.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, bindingID := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &state
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()

	conversations := conversation.NewStore(l, nil)
	route, err := conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversations.OpenEndpoint(ctx, "dag-create-test-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "dag-open", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGCreateCommand{
		AttachmentCoordinate: seam.AttachmentCoordinate{
			Endpoint:           endpoint,
			AttachmentID:       opened.Attachment.AttachmentID,
			AttachmentRevision: opened.Attachment.Revision,
			ConversationID:     route.Target.ConversationID,
		},
		CommandID:              "dag-create-command",
		ExpectedHeadID:         route.Target.HeadID,
		ExpectedGeneration:     route.Target.Generation,
		ExpectedConfigRevision: snapshot.Revision,
		ParentBindingID:        bindingID,
		Definition: seam.DAGDefinition{
			Title: "Create regression",
			Tasks: []seam.DAGTaskSpec{{
				Key:             "task-one",
				Title:           "One",
				StandingAgentID: route.Target.StandingAgentID,
				ModelBindingID:  bindingID,
				Instructions:    "run one",
			}},
		},
	}
	first, err := store.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: first.RunID})
	if err != nil {
		t.Fatalf("readback: %v", err)
	}
	if view.Run == nil || len(view.Run.Tasks) != 1 || view.Run.Tasks[0].Spec.Key != "task-one" {
		t.Fatalf("readback lost persisted DAG: %+v", view.Run)
	}
	if view.Run.Tasks[0].State != "ready" {
		t.Fatalf("task state = %q, want ready", view.Run.Tasks[0].State)
	}
	legacyIntent, err := config.WorkBindingIntentFor(snapshot.Config, bindingID)
	if err != nil {
		t.Fatal(err)
	}
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: legacyIntent.AccountID, RouteInstanceID: legacyIntent.RouteInstanceID, RouteTypeID: legacyIntent.RouteTypeID,
		RouteGeneration: state.RouteGenerations[string(legacyIntent.RouteInstanceID)], CredentialReference: legacyIntent.CredentialReferenceID,
		CredentialGeneration: 1, ConfigurationRevision: snapshot.Revision, BillingLaneID: legacyIntent.BillingLaneID,
		VendorModelID: legacyIntent.VendorModelID, ExecutionMode: legacyIntent.ExecutionMode, ObservationID: "dag-observation",
	}, ObservationAt: time.Now().UTC()}
	routeCommand := cmd
	routeCommand.CommandID = "dag-create-route-model"
	routeCommand.ParentBindingID = ""
	routeCommand.ParentRouteModel = &choice
	routeCommand.Definition = seam.DAGDefinition{Title: "No binding route-model run", Tasks: []seam.DAGTaskSpec{{
		Key: "route-task", Title: "Route model task", StandingAgentID: route.Target.StandingAgentID, RouteModel: &choice, Instructions: "dispatch by route choice",
	}}}
	routeCreated, err := store.CreateDAG(ctx, routeCommand)
	if err != nil {
		t.Fatalf("create route-model DAG without binding: %v", err)
	}
	routeView, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: routeCreated.RunID})
	if err != nil {
		t.Fatalf("read route-model DAG: %v", err)
	}
	if routeView.Run == nil || routeView.Run.ParentRouteModel == nil || *routeView.Run.ParentRouteModel != choice || routeView.Run.ParentBinding != (seam.WorkBindingIntent{}) || len(routeView.Run.Tasks) != 1 || routeView.Run.Tasks[0].Spec.ModelBindingID != "" || routeView.Run.Tasks[0].Spec.RouteModel == nil || *routeView.Run.Tasks[0].Spec.RouteModel != choice {
		t.Fatalf("no-binding route-model choice did not persist exactly: %+v", routeView.Run)
	}
	if admitted, advanceErr := store.Advance(ctx, routeCreated.RunID, 1); advanceErr != nil || admitted != 1 {
		t.Fatalf("no-binding DAG child admission: admitted=%d err=%v", admitted, advanceErr)
	}
	routeView, err = store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: routeCreated.RunID})
	if err != nil || routeView.Run == nil || len(routeView.Run.Tasks[0].Attempts) != 1 || routeView.Run.Tasks[0].Attempts[0].WorkOriginID == "" {
		t.Fatalf("no-binding route choice did not admit a durable child: view=%+v err=%v", routeView.Run, err)
	}
	replayed, err := store.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replayed.Replayed || replayed.RunID != first.RunID || replayed.ReceiptID != first.ReceiptID ||
		replayed.Revision != first.Revision || replayed.Disposition != first.Disposition {
		t.Fatalf("replay = %+v, first = %+v", replayed, first)
	}
	var runs, commands, tasks int
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_runs").Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_commands").Scan(&commands); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks").Scan(&tasks); err != nil {
		t.Fatal(err)
	}
	if runs != 2 || commands != 2 || tasks != 2 {
		t.Fatalf("duplicate persistence after replay: runs=%d commands=%d tasks=%d", runs, commands, tasks)
	}
}
