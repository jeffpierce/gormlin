package config

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/secretstore"
)

// MCP server environment values are secrets (tokens, keys). In memory they are
// plaintext; on disk (settings.json) each is the secretstore protected form.
// sealMCPEnvironment runs at persist, openMCPEnvironment at load.

// sealMCPEnvironment is used by isolated storage callers. Production stages
// all configuration secrets together and settles only after settings publication.
func sealMCPEnvironment(servers []seam.MCPServerConfig) {
	cfg := Config{MCPServers: servers}
	finish := stageConfigSecrets(&cfg)
	finish(true)
}

func mcpEnvSubject(server, name string) string { return "MCP server " + server + " variable " + name }

// openMCPEnvironment replaces protected Environment values with their
// plaintext, in place. upgrade reports that at least one stored value was
// plaintext, so the caller persists once to protect it (receipt logged here).
// A protected value that cannot be opened stays in protected form and is
// logged with its cause; the MCP manager then refuses to start that server rather
// than running with a wrong secret.
func openMCPEnvironment(servers []seam.MCPServerConfig) (upgrade bool) {
	for _, server := range servers {
		for name, value := range server.Environment {
			plain, protected, err := secretstore.Unprotect(value)
			if err != nil {
				// Kept in protected form: the MCP manager refuses to start the server
				// and Admin shows the cause, and the stored value is not lost.
				slog.Default().Error("mcp environment secret could not be opened; the server will not start", "effect", "this MCP server will not start; its stored value is kept", "module", "config", "server", server.Name,
					"variable", name, "store", secretstore.Method(), "receipt", true, "cause", err.Error())
				continue
			}
			if !protected {
				if value != "" {
					upgrade = true
				}
				continue
			}
			server.Environment[name] = string(plain)
		}
	}
	if upgrade {
		slog.Default().Info("mcp environment secrets will be protected", "module", "config", "receipt", true,
			"store", secretstore.Method(), "servers", len(servers))
	}
	return upgrade
}
