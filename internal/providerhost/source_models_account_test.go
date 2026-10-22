package providerhost

// Value-level cover for the ACCOUNT form of gormlin.source-models.v1: which arm
// an enrolled account resolves to, what each arm's answer becomes on the wire,
// and what every unlistable case becomes in the closed cause vocabulary. The
// Provider access is injected in these value-level cases. Runtime/adapter
// identity is exercised separately by source_models_account_runtime_test.go;
// neither file claims a live signed-in account witness.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func accountRequest(accountID string) seam.SourceModelsRequest {
	return seam.SourceModelsRequest{PrincipalID: "p1", CommandID: "c1", AccountID: accountID}
}

// graph is the smallest desired graph that holds one account on one route.
func graph(routeTypeID, baseURL string) providerconfig.Desired {
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:     []providerconfig.Vendor{{ID: "v1", Label: "Vendor", Enabled: true}},
		Accounts:    []providerconfig.Account{{ID: "acct-1", VendorID: "v1", Label: "Account one", Enabled: true}},
		Credentials: []providerconfig.CredentialReference{{ID: "cred-1", AccountID: "acct-1", Enabled: true}},
		Bindings:    []providerconfig.Binding{{ID: "binding-1", RouteID: "route-1", Mode: seam.ExecutionModeOrdinary, Enabled: true}}}
	if routeTypeID != "" {
		settings, _ := json.Marshal(struct {
			SchemaVersion int    `json:"schema_version"`
			BaseURL       string `json:"base_url"`
		}{providerconfig.SchemaVersion, baseURL})
		desired.Routes = []providerconfig.Route{{ID: "route-1", AccountID: "acct-1", TypeID: routeTypeID,
			CredentialID: "cred-1", Label: "Route one", Enabled: true, Settings: settings,
			BillingLaneID: "lane-1", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}}}
	}
	return desired
}

// accountCommand wires the command to one desired graph, with no real provider.
func accountCommand(t *testing.T, desired providerconfig.Desired) *SourceModelsCommand {
	t.Helper()
	command := NewSourceModels("p1", nil, nil, quietLogger())
	command.accounts = func(_ context.Context, accountID string) (SourceModelsAccountRoute, error) {
		return resolveAccountRoute(desired, map[string]int{"route-1": 3}, 7, accountID)
	}
	return command
}

func listAccount(t *testing.T, command *SourceModelsCommand, accountID string) seam.SourceModelsReply {
	t.Helper()
	reply, err := command.List(context.Background(), accountRequest(accountID))
	if err != nil {
		t.Fatalf("List returned a transport error: %v", err)
	}
	if reply.SchemaVersion != seam.SourceModelsSchema || reply.AccountID != accountID {
		t.Fatalf("reply identity wrong: %+v", reply)
	}
	// The account form's source id NAMES THE ACCOUNT. It never claims a
	// credential-discovery row this host would have to re-derive.
	if reply.SourceID != "account:"+accountID {
		t.Fatalf("source id %q does not name the account", reply.SourceID)
	}
	if reply.RouteInstanceID != "" && (reply.RouteInstanceID != "route-1" || reply.RouteGeneration != 3 || reply.ConfigRevision != 7) {
		t.Fatalf("reply did not retain its observed route/config generation: %+v", reply)
	}
	return reply
}

// An enrolled subscription account never falls back to the host-global sign-in
// file when the runtime lease is unavailable.
func TestAnthropicAccountWithoutRuntimeLeaseDoesNotUseAmbientSignIn(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeAnthropicSubscriptionMessages, "https://api.anthropic.com"))
	command.signIn = func(context.Context) ([]seam.ProviderModel, error) {
		t.Fatal("account listing must not use the ambient sign-in file")
		return nil, nil
	}
	reply := listAccount(t, command, "acct-1")
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("account listing claimed an unleased inventory: %+v", reply)
	}
}

func TestCodexAccountWithoutRuntimeLeaseDoesNotUseAmbientExecutable(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOpenAISubscriptionAppServer, ""))
	command.codex = func(context.Context, string) (CodexModelListing, error) {
		t.Fatal("account listing must not launch the ambient Codex executable")
		return CodexModelListing{}, nil
	}
	reply := listAccount(t, command, "acct-1")
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("account listing claimed an unleased inventory: %+v", reply)
	}
}

func TestEnrolledOllamaAccountListsItsOwnRouteEndpoint(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOllamaLocalProxy, "http://127.0.0.1:11434"))
	var asked string
	command.ollama = func(_ context.Context, endpoint, credential string, cloud bool) ([]seam.ProviderModel, error) {
		asked = endpoint
		if credential != "" || cloud {
			t.Fatalf("the local arm passed cloud routing or a credential")
		}
		return []seam.ProviderModel{{ID: "qwen3:8b"}}, nil
	}
	reply := listAccount(t, command, "acct-1")
	if !reply.InventoryObserved || len(reply.Models) != 1 {
		t.Fatalf("the local route did not list: %+v", reply)
	}
	// The ROUTE's own endpoint, never a default and never one the page stated.
	if asked != "http://127.0.0.1:11434" {
		t.Fatalf("listed the wrong endpoint: %q", asked)
	}
}

func TestOllamaAccountWithNoRouteEndpointIsUnsupported(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOllamaLocalProxy, ""))
	command.ollama = func(context.Context, string, string, bool) ([]seam.ProviderModel, error) {
		t.Fatalf("a route with no endpoint must not be contacted")
		return nil, nil
	}
	reply := listAccount(t, command, "acct-1")
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("a route with no endpoint was not refused: %+v", reply)
	}
}

// A key-bearing account is unsupported only while no lister is wired, and it
// lists as soon as one is: the arm is selected by the route, not by the page.
func TestAccountCredentialArmIsUnsupportedUnwiredAndListsWired(t *testing.T) {
	desired := graph(providerconfig.RouteTypeAnthropicAPIMessages, "https://api.anthropic.com")
	unwired := listAccount(t, accountCommand(t, desired), "acct-1")
	if unwired.InventoryObserved || unwired.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("an unwired credential arm claimed something: %+v", unwired)
	}
	wired := accountCommand(t, desired)
	var listed SourceModelsAccountRoute
	WithAccountCredentialLister(func(_ context.Context, route SourceModelsAccountRoute) ([]seam.ProviderModel, error) {
		listed = route
		return []seam.ProviderModel{{ID: "claude-opus-5"}}, nil
	})(wired)
	reply := listAccount(t, wired, "acct-1")
	if !reply.InventoryObserved || len(reply.Models) != 1 {
		t.Fatalf("the wired credential arm did not list: %+v", reply)
	}
	if listed.RouteInstanceID != "route-1" || listed.BaseURL != "https://api.anthropic.com" {
		t.Fatalf("the lister did not receive the resolved route: %+v", listed)
	}
}

func TestAccountCredentialFailureKeepsTheClosedCauseVocabulary(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com"))
	WithAccountCredentialLister(func(context.Context, SourceModelsAccountRoute) ([]seam.ProviderModel, error) {
		return nil, listingFailure(seam.SourceModelsCauseCredentialRejected)
	})(command)
	reply := listAccount(t, command, "acct-1")
	if reply.CauseType != seam.SourceModelsCauseCredentialRejected || len(reply.Models) != 0 {
		t.Fatalf("cause not carried: %+v", reply)
	}
}

func TestUnknownDisabledAndRoutelessAccountsAreRefusedWithoutClaimingACredential(t *testing.T) {
	disabled := graph(providerconfig.RouteTypeAnthropicSubscriptionMessages, "https://api.anthropic.com")
	disabled.Accounts[0].Enabled = false
	cases := map[string]providerconfig.Desired{
		"absent":      graph(providerconfig.RouteTypeAnthropicSubscriptionMessages, "https://api.anthropic.com"),
		"disabled":    disabled,
		"no route":    graph("", ""),
		"unlistable ": graph(providerconfig.RouteTypeAnthropicSubscriptionCLI, ""),
	}
	for name, desired := range cases {
		accountID := "acct-1"
		if name == "absent" {
			accountID = "acct-missing"
		}
		command := accountCommand(t, desired)
		command.signIn = func(context.Context) ([]seam.ProviderModel, error) {
			t.Fatalf("%s: a refused account must not resolve a credential", name)
			return nil, nil
		}
		reply, err := command.List(context.Background(), accountRequest(accountID))
		if err != nil {
			t.Fatalf("%s: List returned a transport error: %v", name, err)
		}
		if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported || len(reply.Models) != 0 {
			t.Fatalf("%s: not refused as unsupported: %+v", name, reply)
		}
	}
}

func TestAccountWithMultipleEnabledRoutesIsNotResolvedByGraphOrder(t *testing.T) {
	desired := graph(providerconfig.RouteTypeAnthropicSubscriptionMessages, "https://api.anthropic.com")
	second := desired.Routes[0]
	second.ID = "route-2"
	second.TypeID = providerconfig.RouteTypeAnthropicAPIMessages
	desired.Routes = append(desired.Routes, second)
	secondBinding := desired.Bindings[0]
	secondBinding.ID, secondBinding.RouteID = "binding-2", "route-2"
	desired.Bindings = append(desired.Bindings, secondBinding)
	command := accountCommand(t, desired)
	command.signIn = func(context.Context) ([]seam.ProviderModel, error) {
		t.Fatal("ambiguous routes must not contact a provider")
		return nil, nil
	}
	reply := listAccount(t, command, "acct-1")
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported || reply.RouteInstanceID != "" {
		t.Fatalf("ambiguous account route was silently selected: %+v", reply)
	}
}

// An account whose graph the host cannot read at all is unsupported, and the
// discovery form is untouched by it.
func TestAccountFormUnwiredLeavesTheDiscoveryFormWorking(t *testing.T) {
	command := NewSourceModels("p1", nil, nil, quietLogger())
	command.codex = func(context.Context, string) (CodexModelListing, error) {
		return catalog(model("gpt-6-astra", true, false)), nil
	}
	account, err := command.List(context.Background(), accountRequest("acct-1"))
	if err != nil || account.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("unwired account form: %+v (err %v)", account, err)
	}
	discovery, err := command.List(context.Background(), codexRequest())
	if err != nil || !discovery.InventoryObserved || len(discovery.Models) != 1 {
		t.Fatalf("the discovery form regressed: %+v (err %v)", discovery, err)
	}
	if discovery.AccountID != "" || discovery.RouteTypeID != "" {
		t.Fatalf("the discovery form claimed an account: %+v", discovery)
	}
}

// One form per request. A mixed or empty request never reaches resolution.
func TestOnlyOneFormIsAdmitted(t *testing.T) {
	mixed := codexRequest()
	mixed.AccountID = "acct-1"
	for name, request := range map[string]seam.SourceModelsRequest{
		"mixed":      mixed,
		"neither":    {PrincipalID: "p1", CommandID: "c1"},
		"no command": {PrincipalID: "p1", AccountID: "acct-1"},
	} {
		if request.ValidForm() {
			t.Fatalf("%s: ValidForm admitted it", name)
		}
		command := accountCommand(t, graph(providerconfig.RouteTypeOpenAISubscriptionAppServer, ""))
		if _, err := command.List(context.Background(), request); err == nil {
			t.Fatalf("%s: List admitted it", name)
		}
	}
	if !accountRequest("acct-1").ValidForm() || !codexRequest().ValidForm() {
		t.Fatalf("a well-formed request of either form was refused")
	}
}

func TestCodexAccountRefusesWithoutRuntimeInsteadOfCallingAmbientLister(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOpenAISubscriptionAppServer, ""))
	command.codex = func(context.Context, string) (CodexModelListing, error) {
		t.Fatal("account listing must not invoke ambient Codex lister")
		return CodexModelListing{}, nil
	}
	reply := listAccount(t, command, "acct-1")
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("account listing did not refuse absent runtime lease: %+v", reply)
	}
}

var _ = appserver.Model{}
