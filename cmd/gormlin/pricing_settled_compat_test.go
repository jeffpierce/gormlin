package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
)

type compatPriceCodec struct{}

func (compatPriceCodec) EncodeBody(seam.DispatchRequest) ([]byte, error) { return []byte("{}"), nil }

// compatHostServer is an OpenAI-compatible host on this computer that counts
// its model listings and can be made to fail them.
type compatHostServer struct {
	*httptest.Server
	reads   atomic.Int32
	failing atomic.Bool
}

func newCompatHostServer(t *testing.T, listing string) *compatHostServer {
	s := &compatHostServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.reads.Add(1)
		if s.failing.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, listing)
	}))
	t.Cleanup(s.Close)
	return s
}

// compatProcess is one run of the provider host on a data root.
type compatProcess struct {
	homes     *homes.Homes
	authority *config.Authority
	resources *providerhost.Resources
	usage     *usage.Store
}

func openCompatProcess(t *testing.T, root string, log *slog.Logger) compatProcess {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, config.Defaults(), config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	store := usage.NewStore(h, log)
	resources, err := providerhost.Open(ctx, providerhost.Options{Homes: h, Config: authority, FingerprintKey: credentialauthority.UnprotectedFingerprintProvider{},
		RequestCodec: compatPriceCodec{}, StreamCodec: anthropic.NewSSECodec(log), Usage: store, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := providerhost.Bootstrap(ctx, resources, authority, providerhost.BootstrapOptions{}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	return compatProcess{homes: h, authority: authority, resources: resources, usage: store}
}

func (p compatProcess) connect(t *testing.T, account, base, kind, source, input, output string, log *slog.Logger) {
	t.Helper()
	connector := providerhost.NewAPIKeyConnector(p.homes, p.authority, p.resources,
		seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}, log)
	defer connector.Close()
	request := seam.APIKeyConnectRequest{Action: "connect", CommandID: seam.NewOpaqueID(), Provider: seam.APIKeyProviderOpenAICompat,
		AccountID: account, AccountLabel: account, AccountPurpose: "api", BillingLaneID: account + "-lane", BillingLaneLabel: account,
		RouteInstanceID: account + "-route", RouteLabel: account, CredentialSourceID: account + "-source", CredentialReferenceID: account + "-ref",
		Compat: &seam.CompatConnect{BaseURL: base + "/v1", HostKind: seam.CompatHostKind(kind), DisplayName: account, PriceSource: seam.CompatPriceSource(source),
			OperatorInputPerMillion: input, OperatorOutputPerMillion: output}}
	operation, finish := connector.Track(request.CommandID)
	reply, err := connector.Connect(operation, request, []byte("key-"+account), nil)
	finish()
	if err != nil || reply.Status != "connected" {
		t.Fatalf("connect %s: status=%q cause=%q err=%v", account, reply.Status, reply.Cause, err)
	}
}

// waitPublished waits for startup recovery to publish each account's route.
func (p compatProcess) waitPublished(t *testing.T, accounts ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		active := map[string]bool{}
		for _, resource := range p.resources.Runtime.Diagnostics().Resources {
			if resource.Active {
				active[resource.RouteInstanceID] = true
			}
		}
		missing := ""
		for _, account := range accounts {
			if !active[account+"-route"] {
				missing = account
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the restart the route of %s did not publish", missing)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// attempt is one request to the account's model as a send records it, under
// the given saved configuration.
func compatAttempt(t *testing.T, snapshot config.Snapshot, account, model string) seam.UsageAttribution {
	t.Helper()
	intent := seam.RouteModelIntent{AccountID: seam.OpaqueID(account), RouteInstanceID: seam.OpaqueID(account + "-route"),
		RouteTypeID: providerconfig.RouteTypeOpenAICompatHTTP, RouteGeneration: snapshot.Config.Providers.RouteGenerations[account+"-route"],
		CredentialReference: seam.CredentialReferenceID(account + "-ref"), CredentialGeneration: 1, ConfigurationRevision: snapshot.Revision,
		BillingLaneID: seam.OpaqueID(account + "-lane"), VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}
	metadata, _, err := config.RouteModelRequestMetadata(snapshot.Config, intent, nil, false)
	if err != nil {
		t.Fatalf("request metadata for %s: %v", account, err)
	}
	coordinate := &seam.RouteModelCoordinate{RouteModelIntent: intent}
	binding := coordinate.BindingProjection()
	return seam.UsageAttribution{AttemptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), AdmittedAt: time.Now().UTC(),
		ConfigRevision: seam.ConfigRevisionInt(int64(snapshot.Revision)), RequestedBinding: binding, SelectedBinding: binding, SelectedRouteModel: coordinate,
		CredentialReferenceID: intent.CredentialReference, CredentialGeneration: 1, Metadata: metadata}
}

// After a restart, with the same saved configuration and nothing listed yet:
// a typed price is in pricing from the start, so a request under a money
// ceiling is admitted and valued at it with no listing read; a host price list
// is read once, bounded, for the first request that needs it, and that request
// is admitted; a price list that cannot be read leaves the request held, with
// a cause that says the list was not read.
func TestCompatPricesApplyFromStartAndAPriceListIsReadOnce(t *testing.T) {
	ctx := context.Background()
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	typed := newCompatHostServer(t, `{"data":[{"id":"local/model"}]}`)
	listed := newCompatHostServer(t, `{"data":[{"id":"vendor/listed","pricing":{"prompt":"0.000002","completion":"0.000004"}}]}`)
	broken := newCompatHostServer(t, `{"data":[{"id":"vendor/broken","pricing":{"prompt":"0.000001","completion":"0.000001"}}]}`)
	root := t.TempDir()

	first := openCompatProcess(t, root, log)
	first.connect(t, "typed", typed.URL, compatdialect.KindCustom, compatdialect.PriceOperator, "0.5", "1.5", log)
	first.connect(t, "listed", listed.URL, compatdialect.KindOpenRouter, compatdialect.PriceListing, "", "", log)
	first.connect(t, "broken", broken.URL, compatdialect.KindOpenRouter, compatdialect.PriceListing, "", "", log)
	if err := first.resources.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The restart: new process state, the same saved configuration, pricing opened after the providers.
	second := openCompatProcess(t, root, log)
	defer func() { _ = second.resources.Close(ctx) }()
	second.waitPublished(t, "typed", "listed", "broken")
	typedReads, listedReads := typed.reads.Load(), listed.reads.Load()
	broken.failing.Store(true)
	prices := &pricingHost{Store: pricing.NewStore(log, nil, nil), log: log, identityAttempts: map[string]string{}, settleAttempts: map[string]time.Time{}}
	attachCompatRates(second.resources, prices)
	valuator := usagevaluation.New(second.usage, prices, usagevaluation.DefaultComparisonTier)
	snapshot, err := second.authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	attempts := map[string]seam.UsageAttribution{}
	var limits []seam.MoneyLimitRule
	for account, model := range map[string]string{"typed": "any/model", "listed": "vendor/listed", "broken": "vendor/broken"} {
		attempts[account] = compatAttempt(t, snapshot, account, model)
		limits = append(limits, seam.MoneyLimitRule{PolicyID: "money-" + account, Scope: seam.UsagePolicyScope(attempts[account]), Enabled: true,
			LimitAmount: "5", Currency: "USD", WindowStart: time.Now().Add(-time.Hour), WindowEnd: time.Now().Add(time.Hour)})
	}
	second.usage.SetPolicyConfigSource(func(context.Context, uint64) (config.Snapshot, error) {
		governed := snapshot
		governed.Config.MoneyLimits = limits
		return governed, nil
	})
	second.usage.RequirePolicy()
	second.usage.SetMoneyPriceQuoter(prices.settledQuote(valuator.Quote))
	second.usage.SetMoneyPolicyValuator(valuator.ValueCapturedAttempts)

	// A typed price: admitted, valued at it, and nothing listed.
	if err := second.usage.BeginAttempt(ctx, attempts["typed"]); err != nil {
		t.Fatalf("a typed price must be known from start: %v\n%s", err, logs)
	}
	estimate, cause := valuator.Quote(ctx, seam.UsageAttemptView{Attribution: attempts["typed"], Coverage: "complete",
		Counters: seam.UsageCounters{InputTokens: int64Ptr(1000000), OutputTokens: int64Ptr(1000000), CacheReadTokens: int64Ptr(0), CacheWriteTokens: int64Ptr(0)}})
	if cause != "" || estimate.Amount == nil || *estimate.Amount != "2" {
		t.Fatalf("1M in at 0.5 and 1M out at 1.5 is 2: amount=%v cause=%q", estimate.Amount, cause)
	}
	if typed.reads.Load() != typedReads {
		t.Fatal("a typed price needed a model listing")
	}

	// A host price list: read once for the first request that needs it, then admitted.
	if err := second.usage.BeginAttempt(ctx, attempts["listed"]); err != nil {
		t.Fatalf("a host price list must be read before the request is held: %v\n%s", err, logs)
	}
	if got := listed.reads.Load() - listedReads; got != 1 {
		t.Fatalf("the price list was read %d times, want once", got)
	}
	again := compatAttempt(t, snapshot, "listed", "vendor/listed")
	if err := second.usage.BeginAttempt(ctx, again); err != nil || listed.reads.Load()-listedReads != 1 {
		t.Fatalf("a price list already read is not read again: %v reads=%d", err, listed.reads.Load()-listedReads)
	}

	// A price list that cannot be read: held, with the cause saying so.
	var typedErr seam.TypedError
	if err := second.usage.BeginAttempt(ctx, attempts["broken"]); !errors.As(err, &typedErr) {
		t.Fatalf("a request whose price list could not be read must be held: %v", err)
	}
	if strings.Contains(typedErr.Message, "has no published price") || !strings.Contains(typedErr.Message, "have not loaded") {
		t.Fatalf("the hold must not say the model has no price: %q", typedErr.Message)
	}
	held := ""
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="usage: money policy admission"`) && strings.Contains(line, "vendor_model_id=vendor/broken") {
			held = line
		}
	}
	if !strings.Contains(held, "outcome=held") || !strings.Contains(held, "price_list_not_read") {
		t.Fatalf("the hold's price cause names the unread price list: %q", held)
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "rates published at route preparation") && strings.Contains(line, "account_id=typed") {
			t.Log(line)
		}
	}
	t.Log(held)
}

func int64Ptr(v int64) *int64 { return &v }
