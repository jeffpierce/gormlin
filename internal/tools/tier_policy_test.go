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
	if !protected.IsError || !strings.Contains(protected.Content, "protected") || called != 1 {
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
	if got := tools.ActionClass("unknown-family", "unknown-action"); got != tools.ActionExternal {
		t.Fatalf("unknown action class=%q", got)
	}
}

func TestReadOnlyMCPClassificationUsesAcceptedRevision(t *testing.T) {
	revision := seam.ConfigRevisionInt(9)
	seenRevision := seam.ConfigRevision{}
	policy := tools.TierPolicy{MCPServerReadOnly: func(_ context.Context, got seam.ConfigRevision, server string) bool {
		seenRevision = got
		return server == "docs" && got.String() == revision.String()
	}}
	decision := policy.Decide(context.Background(), tools.Origin{PermissionTier: seam.ResolvedPermissionTier{
		Tier: seam.PermissionTierPlan, Source: seam.PermissionTierSourceAdminDefault, ConfigRevision: revision,
	}}, "mcp", "call", tools.Resource{Kind: "mcp", Secondary: "docs"})
	if !decision.Allow || seenRevision.String() != revision.String() {
		t.Fatalf("read-only MCP decision=%+v observed revision=%q", decision, seenRevision.String())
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

	var receipt map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("tier log is not JSON: %v: %s", err, line)
		}
		if record["msg"] == "tool tier decision" {
			receipt = record
		}
	}
	if receipt == nil {
		t.Fatalf("tool tier decision receipt is missing: %s", logs.String())
	}
	for field, want := range map[string]any{"msg": "tool tier decision", "origin_kind": "tool-face", "origin_id": "claude-code",
		"tier": "plan", "tier_source": "admin_default", "config_revision": float64(23), "resource_kind": "database", "resource": "prime"} {
		if got := receipt[field]; got != want {
			t.Errorf("receipt %s = %v, want %v; receipt=%+v", field, got, want, receipt)
		}
	}
}
