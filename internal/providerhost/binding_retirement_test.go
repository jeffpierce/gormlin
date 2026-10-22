package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNewLegacyBindingCommandsCannotCreateIntent(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "binding-retirement.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{ModelCommandMigration(), EnrollmentCommandMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}

	resources := &Resources{Activation: &provideractivation.Authority{}, Runtime: &providerruntime.Registry{}, Credentials: &credentialauthority.Authority{}}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host", Generation: 1}
	modelAdmin := NewModelAdmin(db, &config.Authority{}, resources, slog.New(slog.DiscardHandler))
	model := seam.ProviderModelAdd{CommandID: "new-model-command", ExpectedRevision: 1,
		BaseBinding:           seam.BindingCoordinate{ModelBindingID: "old-binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages, RouteGeneration: 1, VendorModelID: "old-model", ExecutionMode: seam.ExecutionModeOrdinary},
		CredentialReferenceID: "credential", BillingLaneID: "lane", ModelBindingID: "new-binding", VendorModelID: "new-model", Label: "New model", SelectionSource: "manual"}
	_, err = modelAdmin.AddModelBinding(ctx, model, endpoint)
	assertRetiredBindingError(t, err)

	enrollmentAdmin := NewEnrollmentAdmin(db, &config.Authority{}, resources, slog.New(slog.DiscardHandler))
	enrollment := seam.ProviderEnrollment{CommandID: "new-enrollment-command", ExpectedRevision: 1,
		RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages, ExecutionMode: seam.ExecutionModeOrdinary,
		AccountID: "account", AccountLabel: "Account", AccountPurpose: "chat", BillingLaneID: "lane", BillingLaneLabel: "Lane",
		RouteInstanceID: "route", RouteLabel: "Route", CredentialSourceID: "source", CredentialReferenceID: "credential",
		BaseURL: "https://api.anthropic.com", ModelBindingID: "new-binding", VendorModelID: "new-model", BindingLabel: "New model"}
	_, err = enrollmentAdmin.EnrollProvider(ctx, enrollment, endpoint)
	assertRetiredBindingError(t, err)

	read, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	for _, table := range []string{"provider_model_commands", "provider_enrollment_commands"} {
		var count int
		if err := read.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s has new frozen binding intents: count=%d err=%v", table, count, err)
		}
	}
}

func assertRetiredBindingError(t *testing.T, err error) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeProtocolUnqualified || typed.Retryability != seam.RetryNever ||
		typed.UnderlyingCause.Type != "binding_creation_retired" || !strings.Contains(typed.Message, "choose a model in Chat") {
		t.Fatalf("missing actionable typed retirement refusal: %v", err)
	}
}

func TestAcceptedLegacyBindingIntentsRemainReadable(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "accepted-binding.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{ModelCommandMigration(), EnrollmentCommandMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host", Generation: 1}
	model := seam.ProviderModelAdd{CommandID: "accepted-model", ExpectedRevision: 3,
		BaseBinding:           seam.BindingCoordinate{ModelBindingID: "base", AccountID: "account", RouteInstanceID: "route", RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages, RouteGeneration: 1, VendorModelID: "old", ExecutionMode: seam.ExecutionModeOrdinary},
		CredentialReferenceID: "credential", BillingLaneID: "lane", ModelBindingID: "added", VendorModelID: "new", Label: "New", SelectionSource: "manual"}
	modelAdmin := &ModelAdmin{db: db}
	modelDigest := modelRequestDigest(model, endpoint.PrincipalID)
	if _, err = modelAdmin.saveModelIntent(ctx, model, endpoint.PrincipalID, modelDigest,
		frozenTestCommand(model.CommandID, model.ExpectedRevision, endpoint)); err != nil {
		t.Fatal(err)
	}
	modelCommand, found, err := modelAdmin.readModelIntent(ctx, model, endpoint.PrincipalID, modelDigest)
	if err != nil || !found || modelCommand.Config.CommandID != model.CommandID {
		t.Fatalf("accepted model intent unreadable: found=%v err=%v", found, err)
	}

	enrollment := seam.ProviderEnrollment{CommandID: "accepted-enrollment", ExpectedRevision: 3,
		RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages, ExecutionMode: seam.ExecutionModeOrdinary,
		AccountID: "account", AccountLabel: "Account", AccountPurpose: "chat", BillingLaneID: "lane", BillingLaneLabel: "Lane",
		RouteInstanceID: "route", RouteLabel: "Route", CredentialSourceID: "source", CredentialReferenceID: "credential",
		BaseURL: "https://api.anthropic.com", ModelBindingID: "added", VendorModelID: "new", BindingLabel: "New"}
	enrollmentCommand := frozenTestCommand(enrollment.CommandID, enrollment.ExpectedRevision, endpoint)
	enrollmentCommand.Credentials = []credentialauthority.ActivationPlan{{Enroll: &credentialauthority.EnrollSourceRequest{}, Register: &credentialauthority.RegisterReferenceRequest{}}}
	enrollmentAdmin := &EnrollmentAdmin{db: db}
	enrollmentDigest := enrollmentRequestDigest(enrollment, endpoint)
	if _, err = enrollmentAdmin.saveEnrollmentIntent(ctx, enrollment, endpoint, enrollmentDigest, enrollmentCommand); err != nil {
		t.Fatal(err)
	}
	readCommand, found, err := enrollmentAdmin.readEnrollmentIntent(ctx, enrollment, endpoint, enrollmentDigest)
	if err != nil || !found || readCommand.Config.CommandID != enrollment.CommandID {
		t.Fatalf("accepted enrollment intent unreadable: found=%v err=%v", found, err)
	}
}
