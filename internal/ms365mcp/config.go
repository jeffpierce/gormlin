package ms365mcp

import (
	"fmt"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ServerName is the stable MCP server name the preset uses.
const ServerName = "ms365"

// scopeArgs are the flags that decide which Graph scopes the server asks for:
// its documented organization mode, whole tool set, read and write (mail,
// calendar, files, Teams and the rest; the project lead, 2026-11-10: "we use the whole M365
// suite"). No --extra-scopes: the server documents that flag for an app
// registration of your own, and organization mode already asks for User.Read.
// Sign-in must use the same flags as the running server so the cache matches.
func scopeArgs() []string {
	return []string{"--org-mode"}
}

// serverEnv is the non-secret environment of both the running server and the
// sign-in helper. Keytar is off, so the cache key lives in a 0600 file beside
// the cache. That is NOT because a sandbox hides the OS credential store: on
// the host a stdio server runs with Full privileges and sees it
// (internal/mcpclient/connect_stdio.go stdioTransport); only an
// operator-selected container confines it.
func (l Layout) serverEnv(s Settings) map[string]string {
	env := map[string]string{
		"MS365_MCP_TENANT_ID":             s.TenantID,
		"MS365_MCP_TOKEN_CACHE_PATH":      l.TokenCache(),
		"MS365_MCP_SELECTED_ACCOUNT_PATH": l.SelectedAccount(),
		"MS365_MCP_USE_KEYTAR":            "false",
	}
	// Unset, the server signs in with its own built-in application.
	if s.ClientID != "" {
		env["MS365_MCP_CLIENT_ID"] = s.ClientID
	}
	return env
}

func envList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// ServerConfig is the ordinary stdio MCP server entry the operator saves in
// Admin. It launches like any other stdio server: on the host with Full
// privileges unless the operator gives it a container.
func (l Layout) ServerConfig(s Settings) (seam.MCPServerConfig, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return seam.MCPServerConfig{}, fmt.Errorf("node_not_found: install Node.js 22 or newer: %w", err)
	}
	if err := checkNodeVersion(node); err != nil {
		return seam.MCPServerConfig{}, err
	}
	shared := true
	return seam.MCPServerConfig{
		Name: ServerName, Enabled: true, Transport: seam.MCPTransportStdio,
		Command: node, Arguments: append([]string{l.Entry()}, scopeArgs()...),
		WorkingDirectory: l.Root, Environment: l.serverEnv(s), HiddenTools: accountTools,
		// One signed-in account and its token cache: every conversation's
		// calls go through the one process that holds them.
		Shared: &shared,
	}, nil
}

// accountTools are the server's own sign-in and account tools. Admin owns the
// account, so agents never see them: a logout call would sign the user out.
var accountTools = []string{"login", "logout", "verify-login", "list-accounts", "select-account", "remove-account"}
