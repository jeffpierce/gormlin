// Accounts witness: drives the real ledger, configuration authority, credential
// authority and provider activation through a second account on one
// environment key (refused by name), disable/enable, a rejected and an accepted
// key replacement (environment -> pasted), a duplicate pasted key (refused),
// removal (stored key erased), the per-account Codex sign-in home, and the
// per-turn route read. No provider is contacted; key verification is stubbed.
// It runs only on request, because it registers the whole host schema:
//
//	GORMLIN_ACCOUNTS_WITNESS=1 go test ./internal/providerhost/ -run TestAccountsWitness -v -count=1
package providerhost_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	_ "github.com/jeffpierce/gormlin/internal/browser/library"
	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	_ "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostmigrations"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	_ "github.com/jeffpierce/gormlin/internal/provideractivation"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
	. "github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
	"github.com/jeffpierce/gormlin/internal/teams"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func init() {
	if os.Getenv("GORMLIN_ACCOUNTS_WITNESS") != "1" {
		return
	}
	hostmigrations.RegisterAll()
	for _, migration := range []ledger.Migration{
		conversation.ChildAdmissionMigration(), conversation.WakeAdmissionMigration(), conversation.WorkFrameMigration(),
		conversation.WorkDispatchMigration(), conversation.WorkAdmissionDecisionMigration(), conversation.ChildResultMigration(), conversation.ChildResultCaptureRefusalMigration(),
		conversation.WorkExecutionMigration(), conversation.ChildStopMigration(), modeldiscovery.Migration(),
		ModelCommandMigration(), EnrollmentCommandMigration(), teams.Migration(), review.Migration(), review.ActionsMigration(),
		alerts.Migration(), alerts.DeliveryMigration(), heartbeat.Migration(), conversation.WakeStopMigration(),
		teams.DeliveryMigration(), teams.ActivityMigration(), standingagent.PalaceInstructionMigration(), standingagent.Migration(),
		review.RevertStateMigration(), modeldiscovery.RouteMigration(), heartbeat.RouteModelMigration(), standingagent.SourceMigration(),
	} {
		ledger.Register(migration)
	}
}

type witnessRequestCodec struct{}

func (witnessRequestCodec) EncodeBody(seam.DispatchRequest) ([]byte, error) {
	return nil, fmt.Errorf("witness codec")
}

type witnessStreamCodec struct{}

func (witnessStreamCodec) Decode(context.Context, io.Reader, seam.OpaqueID, seam.StreamSink) (anthropic.StreamResult, error) {
	return anthropic.StreamResult{}, fmt.Errorf("witness codec")
}

func witnessTopology(t *testing.T, label string, authority *config.Authority, resources *Resources) seam.ProviderTopology {
	t.Helper()
	topology, err := NewAdminReader(authority, resources).ReadProviderTopology(context.Background())
	if err != nil {
		t.Fatalf("%s: topology: %v", label, err)
	}
	t.Logf("=== %s: config=%d runtime=%d state=%s", label, topology.ConfigRevision, topology.RuntimeRevision, topology.RuntimeState)
	for _, account := range topology.Accounts {
		t.Logf("    account %s label=%q enabled=%v", account.ID, account.Label, account.Enabled)
	}
	for _, credential := range topology.Credentials {
		t.Logf("    credential %s account=%s class=%s kind=%s env=%s signin=%s state=%s login=%s previous=%s", credential.ID, credential.AccountID,
			credential.SourceClass, credential.SourceKind, credential.EnvironmentName, credential.SignInLocation,
			credential.SignInState, credential.SignInLogin, credential.SignInPreviousLogin)
		if credential.SignInNotice != "" {
			t.Logf("      notice[%s]: %s", credential.SignInNoticeCause, credential.SignInNotice)
		}
	}
	for _, route := range topology.Routes {
		t.Logf("    route %s account=%s enabled=%v availability=%s cause=%s message=%q", route.ID, route.AccountID, route.Enabled,
			route.Availability, route.UnavailableCause, route.UnavailableMessage)
	}
	for _, lane := range topology.BillingLanes {
		t.Logf("    lane %s label=%q", lane.ID, lane.Label)
	}
	return topology
}

func TestAccountsWitness(t *testing.T) {
	if os.Getenv("GORMLIN_ACCOUNTS_WITNESS") != "1" {
		t.Skip("witness harness")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Setenv("OPENAI_API_KEY", "sk-witness-personal-key-0000000000")
	db, err := homes.Open(filepath.Dir(filepath.Join(dir, "ledger.sqlite")), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if from, to, err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate %d->%d: %v", from, to, err)
	}
	seed := config.PathDefaults()
	seed.DataRoot, seed.LedgerPath = dir, filepath.Join(dir, "ledger.sqlite")
	seed.CodexHome, seed.ClaudeCredentialsPath = filepath.Join(dir, "codex-cli-home"), filepath.Join(dir, "claude", ".credentials.json")
	seed.MemoryDatabaseDirectory, seed.ShellUDF = filepath.Join(dir, "memory"), filepath.Join(dir, "shell-udf")
	authority, err := config.OpenAuthorityWithOptions(ctx, db, seed, config.InitialSeedOptions{FreshEmptyProviders: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	resources, err := Open(ctx, Options{Ledger: db, Config: authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
		RequestCodec: witnessRequestCodec{}, StreamCodec: witnessStreamCodec{}, ManagedHomeRoot: filepath.Join(dir, "native-homes"), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resources.Close(context.Background()) }()
	if _, err := Bootstrap(ctx, resources, authority, BootstrapOptions{}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "witness-endpoint", PrincipalID: "witness-principal", HostID: "witness-host", Generation: 1}
	enroll := NewProviderRouteEnrollmentAdmin(db, authority, resources, log)
	request := func(account string) seam.ProviderRouteEnrollment {
		return seam.ProviderRouteEnrollment{CommandID: seam.NewOpaqueID(), RouteTypeID: "openai.api.http", ExecutionMode: seam.ExecutionModeOrdinary,
			AccountID: account, AccountLabel: "OpenAI API " + account, AccountPurpose: "API", BillingLaneID: "lane-" + account, BillingLaneLabel: "Lane " + account,
			RouteInstanceID: "route-" + account, RouteLabel: "OpenAI API " + account, CredentialSourceID: "source-" + account,
			CredentialReferenceID: "ref-" + account, BaseURL: "https://api.openai.com", EnvironmentName: "OPENAI_API_KEY"}
	}
	if _, err := enroll.EnrollProviderRoute(ctx, request("personal"), endpoint); err != nil {
		t.Fatalf("enroll personal: %v", err)
	}
	witnessTopology(t, "after personal env-key account", authority, resources)

	_, err = enroll.EnrollProviderRoute(ctx, request("second-env"), endpoint)
	t.Logf("=== second account on the same environment key -> %v", err)
	if err == nil || !strings.Contains(err.Error(), "already uses the key in your environment") {
		t.Fatalf("duplicate environment source was not refused by name: %v", err)
	}

	admin := NewAccountAdmin(db, authority, resources, log)
	update := func(action seam.ProviderAccountAction, secret string) (seam.ProviderAccountUpdateReply, error) {
		return admin.UpdateProviderAccount(ctx, seam.ProviderAccountUpdate{CommandID: seam.NewOpaqueID(), AccountID: "personal", Action: action, Secret: secret}, endpoint)
	}
	reply, err := update(seam.ProviderAccountDisable, "")
	t.Logf("=== disable -> receipt=%s rev=%d notices=%v err=%v", reply.ReceiptID, reply.ResultingRevision, reply.Notices, err)
	if err != nil {
		t.Fatal(err)
	}
	witnessTopology(t, "after disable", authority, resources)
	reply, err = update(seam.ProviderAccountEnable, "")
	t.Logf("=== enable -> receipt=%s rev=%d err=%v", reply.ReceiptID, reply.ResultingRevision, err)
	if err != nil {
		t.Fatal(err)
	}
	witnessTopology(t, "after enable", authority, resources)

	WitnessSetKeyVerifier(admin, 0, "credential_rejected")
	_, err = update(seam.ProviderAccountReplaceKey, "sk-witness-revoked-key-2222222222")
	t.Logf("=== replace_key with a key the provider rejects -> %v", err)
	if err == nil {
		t.Fatal("rejected key was saved")
	}
	WitnessSetKeyVerifier(admin, 7, "")
	reply, err = update(seam.ProviderAccountReplaceKey, "sk-witness-company-key-1111111111")
	t.Logf("=== replace_key (env -> pasted company key) -> receipt=%s verified=%v models=%d notices=%v err=%v", reply.ReceiptID, reply.KeyVerified, reply.ModelCount, reply.Notices, err)
	if err != nil {
		t.Fatal(err)
	}
	witnessTopology(t, "after replace_key", authority, resources)
	stored, err := resources.ProtectedMaterial.ReadAPIKey(ctx, "source-personal", "personal", "openai", "RT-OPENAI-API-HTTP")
	t.Logf("=== stored material matches the pasted company key: %v (err=%v)", string(stored) == "sk-witness-company-key-1111111111", err)
	err = WitnessRefuseDuplicateAPIKey(ctx, enroll, []byte("sk-witness-company-key-1111111111"))
	t.Logf("=== pasting the same company key for another account -> %v", err)
	if err == nil {
		t.Fatal("duplicate pasted key was not refused")
	}
	reply, err = update(seam.ProviderAccountRemove, "")
	t.Logf("=== remove -> receipt=%s rev=%d notices=%v err=%v", reply.ReceiptID, reply.ResultingRevision, reply.Notices, err)
	if err != nil {
		t.Fatal(err)
	}
	witnessTopology(t, "after remove", authority, resources)
	_, err = resources.ProtectedMaterial.ReadAPIKey(ctx, "source-personal", "personal", "openai", "RT-OPENAI-API-HTTP")
	t.Logf("=== stored material after remove: %v", err)

	// Per-account Codex sign-in homes are witnessed through real enrollment in
	// TestAccountsWitnessReview (accounts_witness_codex_test.go).

	// Gap 63: which account and model answered each past turn.
	insertAttempt := func(attempt, operation, account, label, lane, class, model string, at int64) {
		attribution := seam.UsageAttribution{AttemptID: seam.OpaqueID(attempt), OperationID: seam.OpaqueID(operation), ConversationID: "conv-witness",
			SelectedBinding: seam.BindingCoordinate{ModelBindingID: seam.OpaqueID("binding-" + account), AccountID: seam.OpaqueID(account),
				RouteInstanceID: seam.OpaqueID("route-" + account), RouteTypeID: "RT-OPENAI-API-HTTP", VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary},
			Metadata: seam.UsageBindingMetadata{AccountLabel: label, BillingLaneID: lane, IntendedClass: class}}
		raw, _ := json.Marshal(attribution)
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO usage_attempts(attempt_id,operation_id,conversation_id,account_id,route_instance_id,model_binding_id,billing_lane_id,admitted_ns,attribution_json,projection_json) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			attempt, operation, "conv-witness", account, "route-"+account, "binding-"+account, lane, at, string(raw), "{}"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	insertAttempt("attempt-1", "op-1", "personal", "OpenAI API personal", "lane-personal", "metered-api", "gpt-5.4", 1)
	insertAttempt("attempt-2", "op-2", "company", "OpenAI API company", "lane-company", "metered-api", "gpt-5.4", 2)
	insertAttempt("attempt-3", "op-3", "personal", "OpenAI API personal", "lane-personal", "metered-api", "gpt-5.4-mini", 3)
	insertAttempt("attempt-4", "op-3", "company", "OpenAI API company", "lane-company", "metered-api", "gpt-5.4", 4)
	turns, err := usage.NewStore(db, log).ReadTurnRoutes(ctx, "conv-witness", []seam.OpaqueID{"op-1", "op-2", "op-3", "op-not-admitted"})
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		t.Logf("=== turn %s answered by %s on %q (lane %s, %s) attempts=%d accounts_changed=%v", turn.OperationID, turn.VendorModelID,
			turn.AccountLabel, turn.BillingLaneID, turn.IntendedClass, turn.Attempts, turn.AccountsChanged)
	}
	if len(turns) != 3 {
		t.Fatalf("turn routes = %d, want 3", len(turns))
	}
}
