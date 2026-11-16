package providerhost

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/codexsignin"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEnrollmentRebaseRetainsFreshSourcePayload(t *testing.T) {
	old := provideractivation.ProviderCommand{Credentials: []credentialauthority.ActivationPlan{{
		Target:   credentialauthority.ResolveTarget{ReferenceID: "ref"},
		Enroll:   &credentialauthority.EnrollSourceRequest{CommandID: "original", Locator: credentialauthority.Locator{Path: "old"}},
		Register: &credentialauthority.RegisterReferenceRequest{CommandID: "register", SourceID: "old"},
	}}}
	next := provideractivation.ProviderCommand{Credentials: []credentialauthority.ActivationPlan{{
		Target:   credentialauthority.ResolveTarget{ReferenceID: "ref"},
		Enroll:   &credentialauthority.EnrollSourceRequest{CommandID: "new", Locator: credentialauthority.Locator{Path: "validated"}},
		Register: &credentialauthority.RegisterReferenceRequest{CommandID: "new-register", SourceID: "validated"},
	}}}
	preserveEnrollmentMutationIDs(&next, old, "ref")
	plan := next.Credentials[0]
	if plan.Enroll.CommandID != "original" || plan.Register.CommandID != "register" || plan.Enroll.Locator.Path != "validated" || plan.Register.SourceID != "validated" {
		t.Fatal("rebase replaced validated payload or lost mutation identity")
	}
}

func TestCompatiblePayerMatchesOnlySameEndpoint(t *testing.T) {
	route := func(id, base string) providerconfig.Route {
		request := compatEnrollment(t, &seam.CompatConnect{BaseURL: base, HostKind: "custom", DisplayName: "Fixture", PriceSource: "operator",
			OperatorInputPerMillion: "1", OperatorOutputPerMillion: "1"})
		return providerconfig.Route{ID: id, TypeID: providerconfig.RouteTypeOpenAICompatHTTP, CredentialID: id, Settings: request.RouteSettings}
	}
	snapshot := config.Snapshot{Config: config.Config{Providers: &config.ProviderState{Desired: providerconfig.Desired{
		Routes:      []providerconfig.Route{route("a", "https://one.example/v1"), route("b", "https://two.example/v1")},
		Credentials: []providerconfig.CredentialReference{{ID: "a", SourceID: "source-a", AccountID: "account-a"}, {ID: "b", SourceID: "source-b", AccountID: "account-b"}},
	}}}}
	got := compatibleEndpointHolders(snapshot, currentSourceHolders(snapshot), "https://ONE.example:443/v1/")
	if len(got) != 1 || got["source-a"].accountID != "account-a" {
		t.Fatal("duplicate predicate did not isolate endpoint payer")
	}
	if len(compatibleEndpointHolders(snapshot, currentSourceHolders(snapshot), "https://one.example/other")) != 0 {
		t.Fatal("different endpoint root collided")
	}
	if len(compatibleEndpointHolders(snapshot, currentSourceHolders(snapshot), "")) != 0 {
		t.Fatal("unknown endpoint established payer equality")
	}

}

func TestWrapperChoosesCodexPayloadNotInterpreter(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows npm wrapper fixture")
	}
	dir := t.TempDir()
	for _, name := range []string{"node.exe", "codex.js", "codex.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "codex.cmd")
	if err := os.WriteFile(path, []byte(`@echo off
IF EXIST "%~dp0\node.exe" ("%~dp0\node.exe" "%~dp0\codex.js" %*)`), 0600); err != nil {
		t.Fatal(err)
	}
	targets := wrapperTargets(path)
	if len(targets) != 1 || targets[0] != filepath.Join(dir, "codex.js") {
		t.Fatalf("wrapper returned non-payload targets: %v", targets)
	}
	resolved, ok := finalCodexTarget(targets[0])
	if !ok || resolved != filepath.Join(dir, "codex.exe") {
		t.Fatal("payload did not reach resolver")
	}
	if err := os.Remove(filepath.Join(dir, "codex.exe")); err != nil {
		t.Fatal(err)
	}
	resolved, ok = finalCodexTarget(targets[0])
	if !ok || resolved != filepath.Join(dir, "codex.js") {
		t.Fatal("script-only wrapper support was lost")
	}
	launch, err := managedprocess.New(managedprocess.Options{Binary: resolved, BaseEnv: []string{"PATH=" + dir, "HOME=" + dir, "USERPROFILE=" + dir}})
	if err != nil || launch.Executable() != resolved {
		t.Fatal("resolved script did not preserve managed identity")
	}
	plan, err := codexsignin.NewPlan(resolved, dir)
	if err != nil || plan.Executable != filepath.Join(dir, "node.exe") || len(plan.Arguments) != 2 || plan.Arguments[0] != resolved || plan.Arguments[1] != "login" {
		t.Fatal("sign-in did not preserve script payload")
	}

}

func TestChangedAccountListingFlightReadsCurrentIdentity(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com"))
	var generation atomic.Int32
	generation.Store(1)
	command.accounts = func(context.Context, string) (SourceModelsAccountRoute, error) {
		return SourceModelsAccountRoute{AccountID: "acct-1", RouteInstanceID: "route", RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP, RouteGeneration: int(generation.Load()), CredentialReferenceID: "ref"}, nil
	}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	WithAccountCredentialLister(func(_ context.Context, r SourceModelsAccountRoute) ([]seam.ProviderModel, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return []seam.ProviderModel{{ID: "fixture"}}, nil
	})(command)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	first := make(chan seam.SourceModelsReply, 1)
	go func() { r, _ := command.List(ctx, accountRequestWithID("acct-1", "old")); first <- r }()
	<-started
	generation.Store(2)
	second := make(chan seam.SourceModelsReply, 1)
	go func() {
		req := accountRequestWithID("acct-1", "new")
		req.Force = true
		r, _ := command.List(ctx, req)
		second <- r
	}()
	waitForAccountListingWaiter(t, command)
	close(release)
	<-first
	reply := <-second
	if reply.RouteGeneration != 2 || calls.Load() != 2 || reply.ServedFrom == "coalesced" {
		t.Fatalf("fresh request adopted stale flight: generation=%d calls=%d served=%s", reply.RouteGeneration, calls.Load(), reply.ServedFrom)
	}
}
