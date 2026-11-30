package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type answeringGateway struct {
	seam.MCPGateway
	result seam.MCPCallResult
	err    error
}

func (g answeringGateway) Call(context.Context, string, string, json.RawMessage) (seam.MCPCallResult, error) {
	return g.result, g.err
}

type sentNothing struct{}

func (sentNothing) Error() string         { return "MCP server is not connected" }
func (sentNothing) EffectUncertain() bool { return false }

// Re-review (B): an MCP call that went out and came back uncorrelated, or
// whose answer could not be mapped, has an unknown effect on its unit event.
// An error that says the call was never sent keeps the ordinary effect.
func TestMCPCallErrorKeepsTheUnknownEffect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		deps   Deps
		effect string
	}{
		{"uncorrelated reply", Deps{Gateway: answeringGateway{err: errors.New("MCP call response was not correlated")}}, "unknown"},
		{"answer not mapped", Deps{Gateway: answeringGateway{result: seam.MCPCallResult{Result: json.RawMessage(`{}`)}},
			MapResult: func(context.Context, seam.MCPCallResult) (tools.ToolResult, error) {
				return tools.ToolResult{}, errors.New("MCP returned an unfinished result (task)")
			}}, "unknown"},
		{"never sent", Deps{Gateway: answeringGateway{err: sentNothing{}}}, "observed"},
	} {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		if tc.deps.MapResult == nil {
			tc.deps.MapResult = func(context.Context, seam.MCPCallResult) (tools.ToolResult, error) {
				return tools.TextResult("ok"), nil
			}
		}
		registry := tools.NewRegistry()
		registry.RegisterRich(tools.ToolDefinition{Name: "probe"}, Handler(tc.deps))
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
		_, err := registry.Run(ctx, tools.ToolCall{ID: "call-mcp", Name: "probe",
			Arguments: json.RawMessage(`{"action":"call","server":"files","tool":"write","arguments":{}}`)})
		slog.SetDefault(previous)
		if err != nil {
			t.Fatalf("%s: Run: %v", tc.name, err)
		}
		var event map[string]any
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
				event = record
			}
		}
		if event["effect_state"] != tc.effect {
			t.Errorf("%s: event = %s", tc.name, logs.String())
		}
	}
}
