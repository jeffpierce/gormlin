package providerhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestManagedCodexProcessLaunchTracksUpdateAndRecovery(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the selected desktop installation shape and managed process tree are Windows-specific")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	root := t.TempDir()
	binRoot := filepath.Join(root, "OpenAI", "Codex", "bin")
	oldExe := filepath.Join(binRoot, "version-old", "codex.exe")
	newExe := filepath.Join(binRoot, "version-new", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(oldExe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(newExe), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := buildLocalAppServer(t)
	for _, target := range []string{oldExe, newExe} {
		if err := copyFixture(fixture, target); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(root, "profile")
	t.Setenv("USERPROFILE", profile)
	t.Setenv("CODEX_CLI_PATH", "")
	writeLaunchConfig(t, profile, oldExe)
	var diagnostics bytes.Buffer
	log := slog.New(slog.NewTextHandler(&diagnostics, &slog.HandlerOptions{Level: slog.LevelDebug}))
	owner := newNativeResourceOwner(Options{ManagedHomeRoot: filepath.Join(root, "homes"), BaseEnv: os.Environ()},
		&credentialauthority.Authority{}, log)
	selection := providerconfig.NativeInstallation{Kind: providerconfig.InstallationCodexDesktop, Path: binRoot}
	bundle, err := owner.ensureInstallation(ctx, selection)
	if err != nil {
		t.Fatalf("ensure installation: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_ = bundle.broker.Close(cleanupCtx)
	}()
	affinity, err := seam.NewCodexAccountHomeAffinity(seam.OpaqueID("fixture-account"))
	if err != nil {
		t.Fatal(err)
	}
	home, err := bundle.homes.Prepare(ctx, affinity)
	if err != nil {
		t.Fatalf("prepare isolated home: %v", err)
	}
	credential := launchFixtureCredential{}
	view := credentialauthority.PreparedBindingView{CredentialReference: credential.ReferenceID(), CredentialGeneration: 1,
		ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, Credential: credential}
	first, err := bundle.broker.Acquire(ctx, launchFixtureSpec(home, view, managedhome.PurposeModelDiscovery, "operation-old"))
	if err != nil {
		t.Fatalf("first production broker acquire: %v (%#v)\n%s", err, err, diagnostics.String())
	}
	requester := launchFixtureRequester{participant: first}
	catalog, err := appserver.ListModels(ctx, &requester, appserver.ModelListOptions{})
	if err != nil || catalog.Pages != 1 || len(catalog.Models) != 1 || catalog.Models[0].Model != "fixture-model" {
		t.Fatalf("local model/list through production participant = %+v, %v (underlying %v)", catalog, err, requester.err)
	}
	if first.PID() <= 0 {
		t.Fatalf("first broker had invalid pid %d", first.PID())
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first process cleanup: %v", err)
	}
	assertFixtureProcessExited(t, first.PID())
	if err := os.Remove(oldExe); err != nil {
		t.Fatalf("remove old version after process cleanup: %v", err)
	}
	writeLaunchConfig(t, profile, newExe)

	row := (&CredentialDiscoverer{log: log}).codexRow(ctx, "discovery-after-update")
	if row.State != seam.CredentialSourceFound || row.Endpoint != newExe || row.InstallationPath != binRoot {
		t.Fatalf("discovery after update = %+v; want new executable and the same installation locator", row)
	}

	recoveryCredentials := launchFixtureHistoricalCredentials{credential: credential}
	bundle.recovery, err = codex.NewManagedRecovery(codex.ManagedRecoveryOptions{
		Credentials: recoveryCredentials, Homes: bundle.homes, Coordinator: bundle.broker, Logger: log,
	})
	if err != nil {
		t.Fatalf("controlled recovery observer: %v", err)
	}
	owner.rememberRoute("fixture-route", 1, bundle)
	attempt := launchFixtureAttempt(affinity, credential)
	resolved, err := owner.ResolveRecovery(ctx, attempt)
	if err != nil {
		t.Fatalf("production recovery selection: %v", err)
	}
	observation := resolved.Provider.Inspect(ctx, attempt, resolved.Credential)
	if observation.Qualified {
		t.Fatal("fixture thread unexpectedly qualified remote recovery evidence")
	}
	if err := bundle.broker.Close(ctx); err != nil {
		t.Fatalf("coordinator cleanup: %v", err)
	}
	rpcData, err := os.ReadFile(filepath.Join(home.Path(), "fixture-rpc-methods.txt"))
	// The fixture thread is legacy, so recovery reads it once without turns and once in full.
	if err != nil || strings.Count(string(rpcData), "model/list\n") != 1 || strings.Count(string(rpcData), "thread/read\n") != 2 || strings.Contains(string(rpcData), "turn/start\n") {
		t.Fatalf("actual fixture RPC effects = %q, error=%v; want one model/list, two thread/reads, no model turn", rpcData, err)
	}

	data, err := os.ReadFile(filepath.Join(home.Path(), ".gormlin-codex-process-history.jsonl"))
	if err != nil {
		t.Fatalf("read actual process history: %v", err)
	}
	var records []managedhome.ProcessLaunch
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		var record managedhome.ProcessLaunch
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("decode process history: %v", err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].Executable != oldExe || records[1].Executable != newExe ||
		records[0].PID <= 0 || records[1].PID <= 0 || records[0].PID == records[1].PID ||
		records[0].CreationToken == "" || records[1].CreationToken == "" || records[0].CreationToken == records[1].CreationToken ||
		records[0].Fingerprint == "" || records[1].Fingerprint == "" || records[0].Fingerprint == records[1].Fingerprint {
		t.Fatalf("append-only launch history = %+v; want exactly the old and updated executable/process identities", records)
	}
	assertFixtureProcessExited(t, records[1].PID)
	t.Logf("observed process launches: old pid=%d executable=%s fingerprint=%s; updated recovery pid=%d executable=%s fingerprint=%s",
		records[0].PID, records[0].Executable, records[0].Fingerprint,
		records[1].PID, records[1].Executable, records[1].Fingerprint)
	t.Log("actual_fixture_model_list=1 actual_fixture_thread_read=1 turn_start=0 process_history_records=2 both_processes_exited=true external_provider_calls=0")
}

func launchFixtureSpec(home *managedhome.Home, view credentialauthority.PreparedBindingView, purpose managedhome.Purpose, operation string) managedbroker.Spec {
	a := home.Affinity()
	binding := seam.BindingCoordinate{ModelBindingID: "fixture-model-binding", VendorModelID: "fixture-model",
		AccountID: a.AccountID, RouteInstanceID: "fixture-route",
		RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", RouteGeneration: 1,
		ExecutionMode: seam.ExecutionModeNativeAgent}
	if purpose == managedhome.PurposeModelDiscovery {
		binding.ModelBindingID, binding.VendorModelID = "", ""
	}
	return managedbroker.Spec{Home: home, Admission: managedprocess.Admission{AccountID: a.AccountID, Binding: view},
		Binding: binding, OperationID: operation, TraceID: "trace-" + operation, Kind: purpose}
}

type launchFixtureRequester struct {
	participant appserver.ModelListRequester
	err         error
}

func (r *launchFixtureRequester) Do(ctx context.Context, method string, params, out any) error {
	r.err = r.participant.Do(ctx, method, params, out)
	return r.err
}

func launchFixtureAttempt(affinity seam.NativeHomeAffinity, credential launchFixtureCredential) seam.SavedProviderAttempt {
	binding := seam.BindingCoordinate{ModelBindingID: "fixture-model-binding", AccountID: affinity.AccountID,
		RouteInstanceID: "fixture-route", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", RouteGeneration: 1,
		VendorModelID: "fixture-model", ExecutionMode: seam.ExecutionModeNativeAgent}
	session := seam.ProviderSession{ProviderSessionID: "fixture-thread", ProviderTurnID: "fixture-turn"}
	operation := seam.OpaqueID("operation-recovery")
	authority := &seam.AttemptAuthority{NativeHome: affinity, OperationID: operation, TraceID: "trace-recovery",
		ReceiptID: "receipt-fixture", AcceptedAt: time.Now().UTC(), Binding: binding,
		CredentialReferenceID: credential.ReferenceID(), CredentialGeneration: 1}
	return seam.SavedProviderAttempt{OperationID: operation, ConversationID: "fixture-conversation", AcceptedHead: "fixture-head",
		Authority: authority, Decision: seam.ContinuationDecision{NativeHome: affinity, CredentialSource: credential.SourceIdentity(), Session: &session},
		Session: session, State: "pending", LocalOutcome: "provider_outcome_unknown"}
}

type launchFixtureCredential struct{}

func (launchFixtureCredential) ReferenceID() seam.CredentialReferenceID { return "fixture-credential" }
func (launchFixtureCredential) Generation() int64                       { return 1 }
func (launchFixtureCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (launchFixtureCredential) SourceIdentity() string                  { return "fixture-source" }
func (launchFixtureCredential) Env() []string                           { return nil }
func (launchFixtureCredential) ApplyCodexAuth(ctx context.Context, target seam.CodexAuthTarget) error {
	if err := target.SetTokenRefresher(func(context.Context, string) (string, string, string, error) {
		return "", "", "", fmt.Errorf("fixture token refresh is not enabled")
	}); err != nil {
		return err
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, time.Now().Add(time.Hour).Unix())))
	return target.ApplyChatGPTAuth(ctx, "e30."+payload+".fixture", "fixture-account")
}

type launchFixtureHistoricalCredentials struct{ credential launchFixtureCredential }

func (c launchFixtureHistoricalCredentials) ObserveHistoricalRecovery(_ context.Context, request credentialauthority.HistoricalRecoveryRequest) (credentialauthority.PreparedBindingView, error) {
	return credentialauthority.PreparedBindingView{CredentialReference: request.Authority.CredentialReferenceID,
		CredentialGeneration: request.Authority.CredentialGeneration, ExpectedAuthClass: seam.AuthClassSubscriptionOAuth,
		Credential: c.credential}, nil
}

func buildLocalAppServer(t *testing.T) string {
	t.Helper()
	source := `package main
import("bufio";"encoding/json";"fmt";"os")
type request struct{ ID json.RawMessage ` + "`json:\"id\"`" + `; Method string ` + "`json:\"method\"`" + `; Params json.RawMessage ` + "`json:\"params\"`" + ` }
func main(){ scanner:=bufio.NewScanner(os.Stdin); scanner.Buffer(make([]byte,4096),1<<20); account:=""
for scanner.Scan(){ var q request; if json.Unmarshal(scanner.Bytes(),&q)!=nil || len(q.ID)==0 { continue }; var result any
f,e:=os.OpenFile("fixture-rpc-methods.txt",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600);if e!=nil{os.Exit(3)};_,_=fmt.Fprintln(f,q.Method);_=f.Close()
switch q.Method { case "initialize": result=map[string]any{"userAgent":"local-fixture","codexHome":os.Getenv("CODEX_HOME"),"platformFamily":"test","platformOs":"windows"}
case "account/login/start": var p struct{ Account string ` + "`json:\"chatgptAccountId\"`" + ` }; _=json.Unmarshal(q.Params,&p); account=p.Account; result=map[string]any{"type":"chatgptAuthTokens"}
case "account/read": result=map[string]any{"account":map[string]any{"type":"chatgpt"},"workspaceRouting":map[string]any{"chatgptAccountId":account}}
case "model/list": result=map[string]any{"data":[]any{map[string]any{"id":"fixture-model","model":"fixture-model","displayName":"Fixture Model","defaultReasoningEffort":"medium","supportedReasoningEfforts":[]any{}}},"nextCursor":nil}
case "thread/read": result=map[string]any{"thread":map[string]any{"id":"fixture-thread"},"turns":[]any{}}
default: fmt.Printf("{\"id\":%s,\"error\":{\"code\":-32601,\"message\":\"fixture method unavailable\"}}\n",q.ID); continue }
encoded,_:=json.Marshal(result); fmt.Printf("{\"id\":%s,\"result\":%s}\n",q.ID,encoded) }
}`
	sourcePath := filepath.Join(t.TempDir(), "appserver_fixture.go")
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "codex-fixture.exe")
	command := exec.Command("go", "build", "-o", binary, sourcePath)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build isolated app-server fixture: %v\n%s", err, output)
	}
	return binary
}

func copyFixture(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o700)
}

func writeLaunchConfig(t *testing.T, profile, executable string) {
	t.Helper()
	path := filepath.Join(profile, codexConfigDir, codexConfigFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "[mcp_servers.node_repl.env]\nCODEX_CLI_PATH = '" + executable + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertFixtureProcessExited(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		output, err := exec.Command("tasklist.exe", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").CombinedOutput()
		if err == nil && !strings.Contains(string(output), fmt.Sprintf("\"%d\"", pid)) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("local app-server PID %d remains after managed cleanup", pid)
}
