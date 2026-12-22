package ms365mcp

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	serverPackage = "@softeria/ms-365-mcp-server"
	tokenCacheEnv = "MS365_MCP_TOKEN_CACHE_PATH"
)

// ShareUnsetEntries returns the servers with every Microsoft 365 entry that
// does not say whether it is shared set to shared, and the names it set. The
// server keeps one signed-in account's token cache, which one process may
// hold; setup writes shared itself, but entries saved before that setting
// existed have none. An entry saved as shared or not shared is left alone.
func ShareUnsetEntries(servers []seam.MCPServerConfig) ([]seam.MCPServerConfig, []string) {
	out := append([]seam.MCPServerConfig(nil), servers...)
	var names []string
	for i := range out {
		if out[i].Shared == nil && declaresServer(out[i]) {
			shared := true
			out[i].Shared = &shared
			names = append(names, out[i].Name)
		}
	}
	return out, names
}

// declaresServer reports whether a stdio entry says it runs the Microsoft 365
// server: an argument is the package's own script or its npm name, or the
// environment names the server's token cache. The entry's name says nothing.
func declaresServer(cfg seam.MCPServerConfig) bool {
	if cfg.Transport != seam.MCPTransportStdio {
		return false
	}
	if _, ok := cfg.Environment[tokenCacheEnv]; ok {
		return true
	}
	if _, ok := cfg.EnvironmentFrom[tokenCacheEnv]; ok {
		return true
	}
	for _, arg := range cfg.Arguments {
		arg = strings.ToLower(strings.ReplaceAll(arg, "\\", "/"))
		if arg == serverPackage || strings.HasPrefix(arg, serverPackage+"@") ||
			strings.HasSuffix(arg, "/node_modules/"+serverPackage+"/dist/index.js") {
			return true
		}
	}
	return false
}
