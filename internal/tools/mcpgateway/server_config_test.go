package mcpgateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
)

// statusFromConfig reports each saved server at the live revision, the way
// the manager does once it has taken a revision.
type statusFromConfig struct {
	seam.MCPGateway
	authority *config.Authority
}

func (g statusFromConfig) Status(context.Context) ([]seam.MCPServerState, error) {
	current := g.authority.Current()
	out := []seam.MCPServerState{}
	for _, s := range current.Config.MCPServers {
		state := "stopped"
		if s.Enabled {
			state = "connected"
		}
		out = append(out, seam.MCPServerState{Name: s.Name, SavedEnabled: s.Enabled, State: state, ConfigRevision: current.Revision})
	}
	return out, nil
}

// add, update and remove go through the Admin config patch: each lands a new
// revision, other rows keep their redacted URL and literal environment, and a
// DAG worker using the Prime role can read status and is refused a write with a typed cause.
func TestServerConfigAddUpdateRemove(t *testing.T) {
	if schema := mcpgateway.Definition().InputSchema; !json.Valid(schema) || !strings.Contains(string(schema), `"remove"]`) {
		t.Fatalf("mcp schema is not valid JSON with the config actions: %s", schema)
	}
	var logs bytes.Buffer
	ctx, root, log := context.Background(), t.TempDir(), slog.New(slog.NewJSONHandler(&logs, nil))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	seed.MCPServers = []seam.MCPServerConfig{
		{Name: "remote", Transport: "streamable-http", URL: "https://example.test/mcp?token=abc", Enabled: true},
		{Name: "local", Transport: "stdio", Command: "node", Environment: map[string]string{"KEY": "literal"}},
	}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	handler := mcpgateway.Handler(mcpgateway.Deps{Gateway: statusFromConfig{authority: authority}, Config: authority, Log: log})
	primeOrigin := tools.WithOrigin(ctx, tools.Origin{Kind: "local-gui"})
	prime := tools.WithExecutionContext(primeOrigin, tools.ExecutionContext{StandingAgentID: seam.StandingAgentID, OperationID: "op",
		AcceptedOrigin:          &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conversation", AttachmentID: "attachment"}},
		IsDelegatedConversation: func(context.Context) (bool, error) { return false, nil },
	})
	run := func(ctx context.Context, args string) (map[string]any, tools.ToolResult, error) {
		result, err := handler(ctx, tools.ToolCall{ID: "c", Name: "mcp", Arguments: json.RawMessage(args)})
		var reply map[string]any
		if err == nil {
			_ = json.Unmarshal([]byte(result.Content), &reply)
		}
		return reply, result, err
	}

	start := authority.Current().Revision
	reply, _, err := run(prime, `{"action":"add","server_name":"echo-test","server_config":{"transport":"stdio","command":"cmd","arguments":["/c","echo","hi there"],"enabled":false}}`)
	if err != nil || reply["outcome"] != "applied" || authority.Current().Revision != start+1 || reply["status_settled"] != true {
		t.Fatalf("add: %v %v", reply, err)
	}
	if _, ok := reply["config_revision"]; ok {
		t.Fatalf("config revision was returned to the agent: %v", reply)
	}
	if _, ok := reply["previous_config_revision"]; ok {
		t.Fatalf("config provenance was returned to the agent: %v", reply)
	}
	if !strings.Contains(logs.String(), `"config_revision":2`) || !strings.Contains(logs.String(), `"read_revision":1`) {
		t.Fatalf("config provenance missing from host log: %s", logs.String())
	}
	if reply["status"].(map[string]any)["state"] != "stopped" {
		t.Fatalf("add status: %v", reply["status"])
	}
	reply, _, err = run(prime, `{"action":"update","server_name":"echo-test","server_config":{"enabled":true}}`)
	if err != nil || reply["status"].(map[string]any)["state"] != "connected" {
		t.Fatalf("update: %v %v", reply, err)
	}
	saved := authority.Current().Config.MCPServers
	if len(saved) != 3 || saved[0].URL != "https://example.test/mcp?token=abc" || saved[1].Environment["KEY"] != "literal" ||
		strings.Join(saved[2].Arguments, "|") != "/c|echo|hi there" || !saved[2].Enabled {
		t.Fatalf("saved list after update: %+v", saved)
	}
	if _, result, _ := run(prime, `{"action":"update","server_name":"echo-test","server_config":{"command":" padded"}}`); !result.IsError {
		t.Fatalf("invalid update was not rejected: %s", result.Content)
	}
	reply, _, err = run(prime, `{"action":"remove","server_name":"echo-test"}`)
	if err != nil || reply["outcome"] != "applied" || reply["status"] != nil || reply["status_settled"] != true || len(authority.Current().Config.MCPServers) != 2 {
		t.Fatalf("remove: %v %v", reply, err)
	}
	worker := tools.WithExecutionContext(ctx, tools.ExecutionContext{StandingAgentID: seam.StandingAgentID,
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}},
	})
	if status, result, err := run(worker, `{"action":"status"}`); err != nil || result.IsError || status["servers"] == nil {
		t.Fatalf("worker status: %v %v", status, err)
	}
	_, _, err = run(worker, `{"action":"remove","server_name":"local"}`)
	var typed seam.TypedError
	if err == nil || !strings.Contains(err.Error(), string(seam.CodeAgentProtected)) || len(authority.Current().Config.MCPServers) != 2 {
		t.Fatalf("worker was not refused: %v", err)
	}
	if ok := asTyped(err, &typed); !ok || typed.UnderlyingCause.Type != "only_prime_may_configure_mcp_servers" {
		t.Fatalf("worker refusal cause: %+v", typed)
	}
	assistantExec := tools.ExecutionContextFrom(prime)
	assistantExec.StandingAgentID = "agent:assistant:main"
	assistantExec.StandingAgentAuthority = authority
	assistant := tools.WithExecutionContext(prime, assistantExec)
	const addAssistant = `{"action":"add","server_name":"assistant-test","server_config":{"transport":"stdio","command":"cmd","enabled":false}}`
	checkGrant := func(granted bool) {
		t.Helper()
		receipt, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
			Patch: seam.ConfigPatch{StandingAgentFullAuthority: &seam.StandingAgentFullAuthorityEdit{StandingAgentID: assistantExec.StandingAgentID, Granted: granted}}})
		if err != nil || receipt.Outcome != "applied" {
			t.Fatalf("save grant %t: %+v %v", granted, receipt, err)
		}
	}
	checkRefused := func() {
		t.Helper()
		_, _, err := run(assistant, addAssistant)
		if !asTyped(err, &typed) || typed.UnderlyingCause.Type != seam.StandingAgentLacksFullAuthority ||
			!strings.Contains(err.Error(), "Same authority as Prime") {
			t.Fatalf("assistant refusal: %v", err)
		}
	}
	checkRefused()
	checkGrant(true)
	if reply, _, err := run(assistant, addAssistant); err != nil || reply["outcome"] != "applied" {
		t.Fatalf("granted assistant add: %v %v", reply, err)
	}
	checkGrant(false)
	checkRefused()
	if reply, _, err := run(prime, `{"action":"remove","server_name":"assistant-test"}`); err != nil || reply["outcome"] != "applied" {
		t.Fatalf("prime remove after revocation: %v %v", reply, err)
	}
}

func asTyped(err error, out *seam.TypedError) bool {
	typed, ok := err.(seam.TypedError)
	*out = typed
	return ok
}
