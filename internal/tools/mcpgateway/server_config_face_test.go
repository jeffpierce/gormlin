package mcpgateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
)

// A tool face runs as the role it serves. A face serving Prime may configure
// MCP servers (the project lead's ruling, gormlin:158); a face serving any
// other role is refused. Deps.Config is nil (and the gateway is an inert stub), so a call that passes the Prime
// check stops at "configuration is unavailable", not at the Prime refusal.
func TestServerConfigToolFaceServingPrimeAllowed(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	handler := mcpgateway.Handler(mcpgateway.Deps{Gateway: struct{ seam.MCPGateway }{}, Log: log})
	call := func(role string) error {
		ctx := tools.WithOrigin(context.Background(), tools.Origin{Kind: seam.FaceOriginKind, ID: "codex"})
		ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{StandingAgentID: seam.OpaqueID(role), OperationID: "op"})
		ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: seam.FacePrincipal("codex"), FaceRole: role, OperationID: "op"})
		_, err := handler(ctx, tools.ToolCall{ID: "c", Name: "mcp", Arguments: json.RawMessage(`{"action":"remove","server_name":"x"}`)})
		return err
	}

	err := call(string(seam.StandingAgentID))
	if err == nil || strings.Contains(err.Error(), string(seam.CodeAgentProtected)) {
		t.Fatalf("a face serving Prime was refused as non-Prime (want the unavailable-config error): %v", err)
	}
	if !strings.Contains(buf.String(), "mcp server config allowed for tool face") || !strings.Contains(buf.String(), "face_id=codex") || !strings.Contains(buf.String(), "face_role=agent:prime:main") {
		t.Fatalf("allow decision was not logged with face id and role: %s", buf.String())
	}

	err = call("agent:gormwright:main")
	var typed seam.TypedError
	if !asTyped(err, &typed) || typed.UnderlyingCause.Type != "only_prime_may_configure_mcp_servers" {
		t.Fatalf("a face serving another role was not refused: %v", err)
	}
}
