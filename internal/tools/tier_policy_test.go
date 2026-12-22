package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
)

func TestRegistryEnforcesFrozenPermissionTier(t *testing.T) {
	root := t.TempDir()
	registry := tools.NewRegistry()
	called := 0
	registry.RegisterRich(fs.FamilyDefinition(), func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		called++
		return tools.TextResult("ran"), nil
	})
	call := func(tier seam.PermissionTier, path string) tools.ToolResult {
		t.Helper()
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
			OperationID: "operation", ConfigRevision: seam.ConfigRevisionInt(7),
			WorkspaceRoot: root, PermissionTier: seam.ResolvedPermissionTier{
				Tier: tier, Source: seam.PermissionTierSourceConversation, ConfigRevision: seam.ConfigRevisionInt(7),
			},
		})
		args, _ := json.Marshal(map[string]any{"action": "write", "path": path, "content": "ignored"})
		result, err := registry.Run(ctx, tools.ToolCall{ID: "call", Name: "fs", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	plan := call(seam.PermissionTierPlan, "inside.txt")
	if !plan.IsError || !strings.Contains(plan.Content, "ERR-TOOL-TIER-DENIED: fs write needs the project tier") || called != 0 {
		t.Fatalf("plan write result=%+v handler_calls=%d", plan, called)
	}
	project := call(seam.PermissionTierProject, "inside.txt")
	if project.IsError || called != 1 {
		t.Fatalf("project workspace write result=%+v handler_calls=%d", project, called)
	}
	outside := call(seam.PermissionTierProject, filepath.Join(root, "..", "outside.txt"))
	if !outside.IsError || !strings.Contains(outside.Content, "outside this conversation's workspace") || called != 1 {
		t.Fatalf("project outside write result=%+v handler_calls=%d", outside, called)
	}
	protected := call(seam.PermissionTierProject, filepath.Join(".git", "config"))
	if !protected.IsError || !strings.Contains(protected.Content, "Credential locations are never read in project mode") || called != 1 {
		t.Fatalf("project protected write result=%+v handler_calls=%d", protected, called)
	}
	full := call(seam.PermissionTierFull, filepath.Join(root, "..", "outside.txt"))
	if full.IsError || called != 2 {
		t.Fatalf("full write result=%+v handler_calls=%d", full, called)
	}
}

func TestActionClassDefaultsUnknownPairsToExternal(t *testing.T) {
	if got := tools.ActionClass("fs", "write"); got != tools.ActionWorkspaceWrite {
		t.Fatalf("fs write class=%q", got)
	}
	if got := tools.ActionClass("fs", "search"); got != tools.ActionRead {
		t.Fatalf("fs search class=%q", got)
	}
	if got := tools.ActionClass("artifact", "get"); got != tools.ActionRead {
		t.Fatalf("artifact get class=%q", got)
	}
	for _, action := range []string{"create", "update"} {
		if got := tools.ActionClass("artifact", action); got != tools.ActionExternal {
			t.Fatalf("artifact %s class=%q", action, got)
		}
	}
	if got := tools.ActionClass("unknown-family", "unknown-action"); got != tools.ActionExternal {
		t.Fatalf("unknown action class=%q", got)
	}
}

// A call to a server the reader reports read-only is a read, so the plan tier
// admits it; the reader is asked about the called server.
func TestReadOnlyMCPServerCallIsARead(t *testing.T) {
	asked := ""
	policy := tools.TierPolicy{MCPServerReadOnly: func(server string) bool {
		asked = server
		return server == "docs"
	}}
	decision := policy.Decide(context.Background(), tools.Origin{PermissionTier: seam.ResolvedPermissionTier{
		Tier: seam.PermissionTierPlan, Source: seam.PermissionTierSourceAdminDefault, ConfigRevision: seam.ConfigRevisionInt(9),
	}}, "mcp", "call", tools.Resource{Kind: "mcp", Secondary: "docs"})
	if !decision.Allow || asked != "docs" {
		t.Fatalf("read-only MCP decision=%+v asked server=%q", decision, asked)
	}
}

func TestFaceTierReceiptNamesTheFaceAndPalaceDatabase(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	registry := tools.NewRegistry()
	called := false
	registry.RegisterRich(tools.ToolDefinition{Name: "palace_memory", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			called = true
			return tools.ToolResult{}, nil
		})
	ctx := tools.WithOrigin(context.Background(), tools.Origin{Kind: "tool-face", ID: "claude-code"})
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "operation-1", ConfigRevision: seam.ConfigRevisionInt(23),
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierPlan,
			Source: seam.PermissionTierSourceAdminDefault, ConfigRevision: seam.ConfigRevisionInt(23)}})
	result, err := registry.Run(ctx, tools.ToolCall{ID: "operation-1", Name: "palace_memory",
		Arguments: json.RawMessage(`{"action":"save","database":"prime"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("plan mode reached the palace family")
	}
	if !result.IsError || !strings.Contains(result.Content,
		`ERR-TOOL-TIER-DENIED: tool face "claude-code" refused palace_memory save: Gormlin's permission mode is plan, which allows reads only; save needs project or full. The operator chooses the mode with default_permission_tier in Gormlin's settings file (gormlin.json).`) {
		t.Fatalf("face denial = %+v", result)
	}

	// The decision is fields on the call's one unit event, not a line of its own.
	var event, fields map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("tier log is not JSON: %v: %s", err, line)
		}
		if record["msg"] == "tool tier decision" {
			t.Fatalf("tier decision written as its own line: %s", line)
		}
		if record["msg"] == "unit.end" && record["unit_kind"] == tools.UnitKindToolRun {
			event = record
			fields, _ = record["fields"].(map[string]any)
		}
	}
	if event == nil || fields == nil {
		t.Fatalf("tool.run unit event is missing: %s", logs.String())
	}
	if event["outcome"] != "refused" || event["effect_state"] != "none" || event["level"] != "INFO" || event["operator_actionable"] != nil || event["operation_id"] != "operation-1" {
		t.Errorf("event = %+v", event)
	}
	if cause, _ := event["cause"].(map[string]any); cause["code"] != tools.CodeToolTierDenied || cause["type"] != "tier_denied" {
		t.Errorf("cause = %+v", event["cause"])
	}
	for field, want := range map[string]any{"origin_kind": "tool-face", "origin_id": "claude-code",
		"tier": "plan", "tier_source": "admin_default", "tier_config_revision": "23", "resource_kind": "database", "resource": "prime",
		"tier_allow": false, "tool": "palace_memory", "failure_kind": "refused"} {
		if got := fields[field]; got != want {
			t.Errorf("field %s = %v, want %v; fields=%+v", field, got, want, fields)
		}
	}
}
