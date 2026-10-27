package providerhost_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/homes"
	. "github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// witnessHost is one real host stack (ledger, configuration authority,
// credential authority, provider activation and runtime) over a temp data
// root. reopen closes the provider resources and opens them again over the
// same ledger and data root: a Gormlin restart as far as accounts care.
type witnessHost struct {
	t         *testing.T
	ctx       context.Context
	dir       string
	log       *slog.Logger
	db        *homes.Homes
	authority *config.Authority
	resources *Resources
	enroll    seam.ProviderRouteEnrollmentAdmin
	admin     seam.ProviderAccountAdmin
	endpoint  seam.SurfaceEndpoint
}

func openWitnessHost(t *testing.T, ctx context.Context) *witnessHost {
	t.Helper()
	h := &witnessHost{t: t, ctx: ctx, dir: t.TempDir(), log: slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})),
		endpoint: seam.SurfaceEndpoint{EndpointID: "witness-endpoint", PrincipalID: "witness-principal", HostID: "witness-host", Generation: 1}}
	db, err := homes.Open(filepath.Dir(filepath.Join(h.dir, "ledger.sqlite")), h.log)
	if err != nil {
		t.Fatal(err)
	}
	h.db = db
	if from, to, err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate %d->%d: %v", from, to, err)
	}
	h.open()
	t.Cleanup(func() {
		_ = h.resources.Close(context.Background())
		h.authority.Close()
		db.Close()
	})
	return h
}

func (h *witnessHost) open() {
	h.t.Helper()
	seed := config.PathDefaults()
	seed.DataRoot, seed.LedgerPath = h.dir, filepath.Join(h.dir, "ledger.sqlite")
	seed.CodexHome, seed.ClaudeCredentialsPath = filepath.Join(h.dir, "codex-cli-home"), filepath.Join(h.dir, "claude", ".credentials.json")
	seed.MemoryDatabaseDirectory, seed.ShellUDF = filepath.Join(h.dir, "memory"), filepath.Join(h.dir, "shell-udf")
	authority, err := config.OpenAuthorityWithOptions(h.ctx, h.db, seed, config.InitialSeedOptions{FreshEmptyProviders: true}, h.log)
	if err != nil {
		h.t.Fatal(err)
	}
	h.authority = authority
	resources, err := Open(h.ctx, Options{Ledger: h.db, Config: h.authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
		RequestCodec: witnessRequestCodec{}, StreamCodec: witnessStreamCodec{}, ManagedHomeRoot: filepath.Join(h.dir, "native-homes"), Logger: h.log})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := Bootstrap(h.ctx, resources, h.authority, BootstrapOptions{}); err != nil {
		h.t.Fatalf("bootstrap: %v", err)
	}
	h.resources = resources
	h.enroll = NewProviderRouteEnrollmentAdmin(h.db, h.authority, resources, h.log)
	h.admin = NewAccountAdmin(h.db, h.authority, resources, h.log)
	WitnessSetKeyVerifier(h.admin, 3, "")
}

func (h *witnessHost) reopen() {
	h.t.Helper()
	h.t.Log("=== RESTART: closing the configuration authority and provider resources, then opening both again over the same ledger and data root")
	if err := h.resources.Close(context.Background()); err != nil {
		h.t.Fatalf("close: %v", err)
	}
	h.authority.Close()
	h.open()
}

func (h *witnessHost) update(account string, action seam.ProviderAccountAction, secret string) (seam.ProviderAccountUpdateReply, error) {
	return h.admin.UpdateProviderAccount(h.ctx, seam.ProviderAccountUpdate{CommandID: seam.NewOpaqueID(), AccountID: account, Action: action, Secret: secret}, h.endpoint)
}

// enrollment builds an Admin Add-account request: an environment-key OpenAI
// API account, a Claude sign-in account, or a Codex account.
func enrollment(kind, account, envName string) seam.ProviderRouteEnrollment {
	r := seam.ProviderRouteEnrollment{CommandID: seam.NewOpaqueID(), ExecutionMode: seam.ExecutionModeOrdinary, AccountID: account,
		AccountLabel: kind + " " + account, AccountPurpose: kind, BillingLaneID: "lane-" + account, BillingLaneLabel: "Lane " + account,
		RouteInstanceID: "route-" + account, RouteLabel: kind + " " + account, CredentialSourceID: "source-" + account, CredentialReferenceID: "ref-" + account}
	switch kind {
	case "Claude":
		r.RouteTypeID, r.BaseURL = "anthropic.subscription.messages", "https://api.anthropic.com"
	case "Codex":
		r.RouteTypeID, r.BaseURL, r.ExecutionMode = "openai.subscription.app-server", "https://api.openai.com/v1", seam.ExecutionModeNativeAgent
	default:
		r.RouteTypeID, r.BaseURL, r.EnvironmentName = "openai.api.http", "https://api.openai.com", envName
	}
	return r
}

// writeClaudeSignIn writes a syntactically valid Claude Code sign-in file.
func writeClaudeSignIn(t *testing.T, path string) {
	t.Helper()
	body := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"witness-access","refreshToken":"witness-refresh","expiresAt":%d,"subscriptionType":"max"}}`,
		time.Now().Add(24*time.Hour).UnixMilli())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeCodexSignIn writes a Codex auth.json holding a ChatGPT login for the
// given ChatGPT account (fake token, valid shape, never sent anywhere).
func writeCodexSignIn(t *testing.T, home, chatgptAccount string) {
	t.Helper()
	part := func(value any) string {
		raw, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	token := part(map[string]any{"alg": "none", "typ": "JWT"}) + "." +
		part(map[string]any{"exp": time.Now().Add(24 * time.Hour).Unix(), "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": chatgptAccount}}) +
		"." + base64.RawURLEncoding.EncodeToString([]byte("witness-signature"))
	doc, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "OPENAI_API_KEY": nil,
		"tokens": map[string]any{"access_token": token, "account_id": chatgptAccount, "refresh_token": "witness-refresh"}})
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), doc, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *witnessHost) sources(label string) {
	summaries, err := h.resources.Credentials.ReadSourceSummaries(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range summaries {
		h.t.Logf("    [%s] ledger source %s account=%s class=%s enabled=%v revision=%d", label, s.SourceID, s.AccountID, s.Class, s.Enabled, s.Revision)
	}
}
