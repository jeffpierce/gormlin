package toolload_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/askuser"
	"github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/tools/child"
	"github.com/jeffpierce/gormlin/internal/tools/computeruse"
	"github.com/jeffpierce/gormlin/internal/tools/contextcompact"
	"github.com/jeffpierce/gormlin/internal/tools/conversations"
	"github.com/jeffpierce/gormlin/internal/tools/dag"
	execTool "github.com/jeffpierce/gormlin/internal/tools/exec"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/tools/introspect"
	"github.com/jeffpierce/gormlin/internal/tools/jobs"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	"github.com/jeffpierce/gormlin/internal/tools/notify"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
	"github.com/jeffpierce/gormlin/internal/tools/plan"
	"github.com/jeffpierce/gormlin/internal/tools/schedule"
	"github.com/jeffpierce/gormlin/internal/tools/skill"
	"github.com/jeffpierce/gormlin/internal/tools/standingagent"
	"github.com/jeffpierce/gormlin/internal/tools/teams"
	"github.com/jeffpierce/gormlin/internal/tools/websearch"
)

// catalog is the model-facing catalog assembled from the real tool packages'
// own definitions (palace through the real Palace projection). It is the
// definitions only; handlers are not exercised here.
func catalog(t *testing.T) []seam.ToolDefinition {
	t.Helper()
	registry := tools.NewRegistry()
	noop := func(_ context.Context, _ tools.ToolCall) (string, error) { return "", nil }
	for _, d := range []tools.ToolDefinition{palacememory.Definition(), palacerecall.Definition()} {
		registry.Register(d, noop)
	}
	if err := palace.Register(registry); err != nil {
		t.Fatal(err)
	}
	for _, d := range []tools.ToolDefinition{
		fs.FamilyDefinition(), browser.FamilyDefinition(), execTool.Definition(), dag.Definition(), jobs.Definition(),
		introspect.Definition(), mcpgateway.Definition(), notify.Definition(), computeruse.Definition(),
		standingagent.Definition(), teams.Definition(), websearch.Definition(), child.Definition(), schedule.Definition(),
		skill.Definition(), conversations.Definition(), plan.PlanDefinition(), plan.TodoDefinition(), askuser.Definition(),
		contextcompact.Definition(),
	} {
		registry.Register(d, noop)
	}
	var out []seam.ToolDefinition
	for _, d := range palace.ModelFacingDefinitions(registry.Definitions()) {
		out = append(out, seam.ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema})
	}
	return out
}

func anthropicBody(t *testing.T, defs []seam.ToolDefinition, deferred map[string]bool) []byte {
	t.Helper()
	type tool struct {
		tools.ToolDefinition
		DeferLoading bool `json:"defer_loading,omitempty"`
	}
	list := make([]tool, 0, len(defs))
	for _, d := range defs {
		list = append(list, tool{tools.ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema}, deferred[d.Name]})
	}
	body, _, err := anthropic.BuildAPIRequestReport(anthropic.RequestInput{
		Model: "claude-sonnet-5-5", MaxTokens: 1024, Tools: list, EnablePromptCache: true,
		Messages: []anthropic.Turn{{Role: "user", Content: seam.TextContent("hello")}},
		System:   []anthropic.SystemBlock{{Type: "text", Text: "system"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestDeferredLoadingMeasurement(t *testing.T) {
	all := catalog(t)
	set := toolload.New(all)
	if set == nil {
		t.Fatal("nothing deferred")
	}
	control := &seam.HostToolControl{Definitions: all, Deferral: set.Deferral()}

	before := anthropicBody(t, all, nil)
	nativeDefs, deferred := control.Advertised(true)
	native := anthropicBody(t, nativeDefs, deferred)
	plainDefs, none := control.Advertised(false)
	plain := anthropicBody(t, plainDefs, none)

	tokensAll := seam.EstimateToolDefinitionTokens(all)
	tokensEager := seam.EstimateToolDefinitionTokens(plainDefs)
	t.Logf("catalog: %d tools, %d deferred, always loaded %d (+tool_search)", len(all), len(deferred), len(all)-len(deferred))
	t.Logf("anthropic body, no deferral:        %d bytes", len(before))
	t.Logf("anthropic body, native defer_loading: %d bytes (full catalog still sent; deferred excluded from model context server-side)", len(native))
	t.Logf("non-native route body (core+search): %d bytes (%.1f%% of before)", len(plain), 100*float64(len(plain))/float64(len(before)))
	t.Logf("model-context tool tokens (seam estimate): before %d, after %d, saved %d", tokensAll, tokensEager, tokensAll-tokensEager)
	t.Logf("deferred: %s", strings.Join(set.DeferredNames(), ","))

	var parsed struct {
		Tools []struct {
			Name         string `json:"name"`
			DeferLoading bool   `json:"defer_loading"`
			CacheControl any    `json:"cache_control"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(native, &parsed); err != nil {
		t.Fatal(err)
	}
	sawSearch, cached := false, 0
	for i, tl := range parsed.Tools {
		if tl.Name == toolload.SearchToolName {
			sawSearch = true
			if tl.DeferLoading {
				t.Fatal("tool_search must not be deferred")
			}
		}
		if tl.DeferLoading && tl.CacheControl != nil {
			t.Fatalf("deferred tool %q carries cache_control (API 400)", tl.Name)
		}
		if tl.CacheControl != nil {
			cached++
		}
		if toolload.Core[tl.Name] && tl.DeferLoading {
			t.Fatalf("core tool %q deferred at %d", tl.Name, i)
		}
	}
	if !sawSearch {
		t.Fatal("native request has no tool_search")
	}
	if len(deferred) != len(all)-countCore(all) {
		t.Fatalf("deferred %d, want everything but the core", len(deferred))
	}
}

func countCore(all []seam.ToolDefinition) int {
	n := 0
	for _, d := range all {
		if toolload.Core[d.Name] {
			n++
		}
	}
	return n
}

func TestSearchLoadsAndNonNativeRouteGainsTheTool(t *testing.T) {
	all := catalog(t)
	set := toolload.New(all)
	control := &seam.HostToolControl{Definitions: all, Deferral: set.Deferral()}

	out, err := set.Search(json.RawMessage(`{"query":"web search internet"}`))
	if err != nil || len(out.Matched) == 0 {
		t.Fatalf("keyword search matched nothing: %v %+v", err, out)
	}
	names := func() map[string]bool {
		defs, _ := control.Advertised(false)
		m := map[string]bool{}
		for _, d := range defs {
			m[d.Name] = true
		}
		return m
	}
	for _, name := range out.Matched {
		if !names()[name] {
			t.Fatalf("%q matched but is not advertised on a non-native route", name)
		}
	}
	if names()["schedule"] && !set.IsLoaded("schedule") {
		t.Fatal("schedule advertised without being loaded")
	}

	sel, err := set.Search(json.RawMessage(`{"query":"select:schedule,nope"}`))
	if err != nil || len(sel.Matched) != 1 || sel.Matched[0] != "schedule" || len(sel.Missing) != 1 {
		t.Fatalf("select: %+v %v", sel, err)
	}
	if !names()["schedule"] {
		t.Fatal("select:schedule did not advertise schedule")
	}
	res := set.Result("c1", sel)
	if len(res.Content.Blocks) != 1 || res.Content.Blocks[0].Type != seam.ContentBlockToolReference || res.Content.Blocks[0].Text != "schedule" {
		t.Fatalf("result is not one tool_reference: %+v", res.Content)
	}

	for _, bad := range []string{`{}`, `{"query":""}`, `{"query":"x","limit":0}`, `{"query":"x","extra":1}`, `not json`} {
		if _, err := set.Search(json.RawMessage(bad)); err == nil {
			t.Fatalf("%s should be refused", bad)
		}
	}
	none, err := set.Search(json.RawMessage(`{"query":"zzzqqq"}`))
	if err != nil || len(none.Matched) != 0 {
		t.Fatalf("no-match: %+v %v", none, err)
	}
	if text := set.Result("c2", none).Content.Blocks[0].Text; !strings.Contains(text, "Deferred tools you can load") {
		t.Fatalf("no-match result does not list what can be loaded: %q", text)
	}
}

func TestToolReferenceReachesAnthropicToolResult(t *testing.T) {
	set := toolload.New(catalog(t))
	out, _ := set.Search(json.RawMessage(`{"query":"select:schedule"}`))
	result := set.Result("toolu_1", out)
	call := seam.ToolCall{ID: "toolu_1", Name: toolload.SearchToolName, Arguments: json.RawMessage(`{"query":"select:schedule"}`)}
	input := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &call},
		{Type: seam.ContentBlockToolResult, ToolResult: &result},
	}}
	body, _, err := anthropic.BuildAPIRequestReport(anthropic.RequestInput{
		Model: "claude-sonnet-5-5", MaxTokens: 1024,
		Messages: []anthropic.Turn{{Role: "user", Content: seam.TextContent("go")}, {Role: "assistant", Content: seam.Content{Blocks: input.Blocks[:1]}},
			{Role: "user", Content: seam.Content{Blocks: input.Blocks[1:]}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `{"type":"tool_reference","tool_name":"schedule"}`) {
		t.Fatalf("tool_result lacks the tool_reference block: %s", body)
	}
}
