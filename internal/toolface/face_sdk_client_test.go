package toolface

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// largeNumberSchema carries an integer past float64's exact range, so a list
// that decoded and re-encoded the schema would change it.
const largeNumberSchema = `{"type":"object","properties":{"limit":{"type":"integer","maximum":9007199254740993}}}`

func toolNames(list *mcp.ListToolsResult) []string {
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func firstText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatalf("result has no content: %+v", result)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("first block is %T, want text", result.Content[0])
	}
	return text.Text
}

func exchangeFor(t *testing.T, rec *recorder, mcpMethod string) exchange {
	t.Helper()
	for _, seen := range rec.exchanges() {
		if seen.mcpMethod == mcpMethod {
			return seen
		}
	}
	t.Fatalf("no %s exchange recorded", mcpMethod)
	return exchange{}
}

// (a) A current-revision SDK client: discovery answered, the list is the role's
// set in name order with the large schema number intact, a Palace memory save
// and get on a temporary store, and the face's receipt names the client and
// protocol 2026-07-28.
func TestSDKClient_CurrentRevision(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "global", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	registry, mounted, missing := MountFamilies([]string{"palace_memory"}, FamilyDeps{Memory: store})
	if len(missing) != 0 {
		t.Fatal(missing)
	}
	large := fakeFamily{name: "zz_large_number", schema: largeNumberSchema}
	registry.RegisterRich(large.definition(), large.handler())
	logs := &syncBuffer{}
	face := seam.FaceConfig{ID: "sdk-face", Label: "sdk-face", Families: mounted}
	s := New(Options{Name: "gormlin-palace", Version: "test", Instructions: "palace tools", Label: face.Identity(),
		FaceID: face.ID, Access: seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite}, Registry: registry,
		Policy: NewPolicy(face, mounted), ReadPermissionTier: fullPermissionTierReader(), Role: testRole,
		RoleTools: testRoleTools, Families: mounted, Log: logs.logger()})
	listening := startFace(t, s)
	rec := newRecorder()
	session := connect(t, listening.Address, "", nil, rec)

	discover := exchangeFor(t, rec, "server/discover")
	for _, want := range []string{`"supportedVersions":["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]`,
		`"tools":{"listChanged":true}`, `"instructions":"palace tools"`, `"resultType":"complete"`} {
		if discover.status != 200 || !strings.Contains(string(discover.body), want) {
			t.Fatalf("discover %d lacks %s: %s", discover.status, want, discover.body)
		}
	}
	if got := session.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Fatalf("negotiated %q, want 2026-07-28", got)
	}

	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	advertised, err := s.advertised(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, len(advertised))
	for _, def := range advertised {
		want = append(want, def.Name)
	}
	if got := toolNames(list); !slices.Equal(got, want) || !slices.IsSorted(got) || !slices.Equal(got, []string{"palace", "zz_large_number"}) {
		t.Fatalf("listed %v, want the role's set %v in name order", got, want)
	}
	listed := exchangeFor(t, rec, "tools/list")
	if !strings.Contains(string(listed.body), `"maximum":9007199254740993`) || !strings.Contains(string(listed.body), `"resultType":"complete"`) {
		t.Fatalf("raw tools/list lost the schema number or the result type: %s", listed.body)
	}

	saved, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "palace", Arguments: map[string]any{"area": "memory",
		"request": map[string]any{"action": "save", "memory": map[string]any{"subject": "sdk witness", "content": "saved over 2026-07-28"}}}})
	if err != nil || saved.IsError {
		t.Fatalf("save: %v %+v", err, saved)
	}
	rows, err := store.Recent(ctx, "global", 25)
	if err != nil || len(rows) != 1 {
		t.Fatalf("durable effect: %+v %v", rows, err)
	}
	got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "palace", Arguments: map[string]any{"area": "memory",
		"request": map[string]any{"action": "get", "memory_id": rows[0].ID}}})
	if err != nil || got.IsError || !strings.Contains(firstText(t, got), "saved over 2026-07-28") {
		t.Fatalf("get: %v %+v", err, got)
	}
	called := exchangeFor(t, rec, "tools/call")
	if !strings.Contains(string(called.body), `"resultType":"complete"`) ||
		!strings.Contains(string(called.body), `"io.modelcontextprotocol/serverInfo":{"name":"gormlin-palace","version":"test"}`) {
		t.Fatalf("tools/call result lacks resultType or serverInfo: %s", called.body)
	}
	logs.waitRecord(t, "tool face client seen", map[string]any{"client": "face-probe", "client_version": "1.0",
		"protocol": "2026-07-28", "era": "current", "receipt": true})
	logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"trigger": "tools/list", "added": "[palace zz_large_number]"})
	for _, seen := range rec.exchanges() {
		if seen.header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("%s %s answered with Mcp-Session-Id", seen.method, seen.mcpMethod)
		}
	}
	t.Logf("current-revision exchanges: %d; tools/list body: %s", len(rec.exchanges()), listed.body)
}

// (b) A client pinned to 2025-06-18: initialize returns 2025-06-18 with
// listChanged false, list and call work as before, a refusal is a result
// carrying the owner's code and the face name, and no response carries
// Mcp-Session-Id.
func TestSDKClient_Legacy20250618(t *testing.T) {
	ctx := context.Background()
	var roleDown atomic.Bool
	failing := fakeFamily{name: "config_reload", run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.ToolResult{}, errors.New("ERR-CONFIG-STALE: the owner refused this reload")
	}}
	logs := &syncBuffer{}
	face := seam.FaceConfig{ID: "legacy-face", Label: "legacy-face", Families: []string{"notify", "config_reload"}}
	s := New(Options{Name: "gormlin-palace", Version: "test", Label: face.Identity(), FaceID: face.ID,
		Registry: faceRegistry(notifyFamily, failing), Policy: NewPolicy(face, face.Families),
		ReadPermissionTier: fullPermissionTierReader(), Role: testRole, Families: face.Families, Log: logs.logger(),
		RoleTools: func(ctx context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
			if roleDown.Load() {
				return nil, errors.New("agents database unavailable")
			}
			return testRoleTools(ctx, role, registry)
		}})
	listening := startFace(t, s)
	rec := newRecorder()
	session := connect(t, listening.Address, "2025-06-18", nil, rec)

	init := session.InitializeResult()
	if init.ProtocolVersion != "2025-06-18" || init.Capabilities.Tools == nil || init.Capabilities.Tools.ListChanged {
		t.Fatalf("initialize = %q tools=%+v, want 2025-06-18 with listChanged false", init.ProtocolVersion, init.Capabilities.Tools)
	}
	initialize := exchangeFor(t, rec, "")
	if !strings.Contains(string(initialize.body), `"capabilities":{"tools":{}}`) || strings.Contains(string(initialize.body), "resultType") {
		t.Fatalf("raw initialize: %s", initialize.body)
	}
	list, err := session.ListTools(ctx, nil)
	if err != nil || !slices.Equal(toolNames(list), []string{"config_reload", "notify"}) {
		t.Fatalf("list: %v %v", toolNames(list), err)
	}
	echo, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: map[string]any{"msg": "hi"}})
	if err != nil || echo.IsError || firstText(t, echo) != "echo:hi" {
		t.Fatalf("call: %v %+v", err, echo)
	}
	owner, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "config_reload", Arguments: map[string]any{}})
	if err != nil || !owner.IsError || firstText(t, owner) != "ERR-CONFIG-STALE: the owner refused this reload" {
		t.Fatalf("owner failure: %v %+v", err, owner)
	}
	roleDown.Store(true)
	refused, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: map[string]any{"msg": "hi"}})
	if err != nil || !refused.IsError || !strings.HasPrefix(firstText(t, refused), tools.CodeToolRoleDenied+`: tool face "legacy-face"`) {
		t.Fatalf("refusal: %v %+v", err, refused)
	}
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "nope", Arguments: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), `unknown tool "nope" on tool face "legacy-face"`) {
		t.Fatalf("unknown tool: %v", err)
	}
	for _, seen := range rec.exchanges() {
		if seen.header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("%s answered with Mcp-Session-Id", seen.method)
		}
		if seen.method == "POST" && seen.status == 200 && !strings.HasPrefix(seen.header.Get("Content-Type"), "application/json") {
			t.Fatalf("POST answered %q", seen.header.Get("Content-Type"))
		}
	}
	logs.waitRecord(t, "tool face client seen", map[string]any{"client": "face-probe", "protocol": "2025-06-18",
		"era": "legacy", "method": "initialize"})
	logs.waitRecord(t, "tool face answered a non-POST request 405", map[string]any{"method": "GET"})
	t.Logf("legacy exchanges: %s", describeExchanges(rec))
}

func describeExchanges(rec *recorder) string {
	var lines []string
	for _, seen := range rec.exchanges() {
		lines = append(lines, fmt.Sprintf("%s %d %s session=%q", seen.method, seen.status, seen.header.Get("Content-Type"), seen.header.Get("Mcp-Session-Id")))
	}
	return strings.Join(lines, "; ")
}
