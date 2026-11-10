package ms365mcp

import (
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ServerName is the stable MCP server name the preset uses.
const ServerName = "ms365"

// scopeArgs are the flags that decide which Graph scopes the server asks for.
// The server runs with its whole work-account tool set, read and write: mail,
// calendar, files, Teams and the rest (Jeff, 2026-11-10: "we use the whole M365
// suite"; it was cut to 14 read-only Teams tools, which nobody asked for).
// User.Read is added because the server's sign-in check reads /me.
// Sign-in must use the same ones as the running server so the cache matches.
func scopeArgs() []string {
	return []string{"--org-mode", "--extra-scopes", "User.Read"}
}

// serverEnv is the non-secret environment of both the running server and the
// sign-in helper. Keytar is off: the sandbox hides OS credential stores from
// the server, so the cache key lives in a 0600 file beside the cache.
func (l Layout) serverEnv(s Settings) map[string]string {
	return map[string]string{
		"MS365_MCP_CLIENT_ID":             s.ClientID,
		"MS365_MCP_TENANT_ID":             s.TenantID,
		"MS365_MCP_TOKEN_CACHE_PATH":      l.TokenCache(),
		"MS365_MCP_SELECTED_ACCOUNT_PATH": l.SelectedAccount(),
		"MS365_MCP_USE_KEYTAR":            "false",
	}
}

func envList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// ServerConfig is the ordinary stdio MCP server entry the operator saves in
// Admin. It runs through the normal sandbox like any other stdio server.
func (l Layout) ServerConfig(s Settings) (seam.MCPServerConfig, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return seam.MCPServerConfig{}, err
	}
	return seam.MCPServerConfig{
		Name: ServerName, Enabled: true, Transport: seam.MCPTransportStdio,
		Command: node, Arguments: append([]string{l.Entry()}, scopeArgs()...),
		WorkingDirectory: l.Root, Environment: l.serverEnv(s), HiddenTools: accountTools,
	}, nil
}

// accountTools are the server's own sign-in and account tools. Admin owns the
// account, so agents never see them: a logout call would sign the user out.
var accountTools = []string{"login", "logout", "verify-login", "list-accounts", "select-account", "remove-account"}
