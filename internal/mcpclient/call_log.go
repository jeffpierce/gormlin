package mcpclient

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func logCallStart(log *slog.Logger, s *runtimeSession, server, tool, callID string, execution tools.ExecutionContext) {
	log.Info("mcp client tool call started", "module", "mcp.client", "server", server, "tool", tool,
		"generation", s.generation, "config_revision", execution.ConfigRevision,
		"connection_config_revision", s.configRevision, "call_id", callID,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
}

func logCallEnd(log *slog.Logger, s *runtimeSession, server, tool, callID string, execution tools.ExecutionContext, started time.Time, outcome, cause string, extra ...any) {
	args := []any{"module", "mcp.client", "server", server, "tool", tool,
		"generation", s.generation, "config_revision", execution.ConfigRevision,
		"connection_config_revision", s.configRevision, "call_id", callID,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	log.Info("mcp client tool call observed", append(args, extra...)...)
}
