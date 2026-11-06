package mcpclient

import (
	"errors"
	"log/slog"
)

func hiddenSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

// errHiddenTool refuses a call to a tool the server's configuration hides.
var errHiddenTool = errors.New("tool_hidden: this MCP tool is hidden by the server's configuration")

func logHiddenTools(s *runtimeSession, hidden, visible int) {
	slog.Info("mcp client catalog tools hidden by configuration", "module", "mcp.client", "server", s.serverName,
		"generation", s.generation, "config_revision", s.configRevision, "hidden_count", hidden, "visible_count", visible,
		"decision", "drop configured hidden_tools from the catalog and refuse calls to them")
}
