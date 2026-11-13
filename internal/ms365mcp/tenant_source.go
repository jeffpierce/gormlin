package ms365mcp

import (
	"os"
	"path/filepath"
	"regexp"
)

// codexTenantPattern is the tenant line of a Microsoft 365 server entry in
// Codex's config: MS365_MCP_TENANT_ID = "<id>".
var codexTenantPattern = regexp.MustCompile(`(?m)^\s*MS365_MCP_TENANT_ID\s*=\s*"([A-Za-z0-9][A-Za-z0-9.-]{0,127})"`)

const codexConfigLimit = 1 << 20

// tenantFromCodex is the tenant ID this user's Codex already signs in to
// Microsoft 365 with (~/.codex/config.toml), or "" when there is none. The project lead,
// 2026-11-10: Gormlin signs in the way Codex does, tenant included, and asks
// the user for nothing. At the general "organizations" address his tenant
// sent the same application and permissions to admin approval. The ID is an
// identifier, not a secret; nothing else is read from the file.
func tenantFromCodex() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil || len(raw) > codexConfigLimit {
		return ""
	}
	match := codexTenantPattern.FindSubmatch(raw)
	if match == nil {
		return ""
	}
	return string(match[1])
}
