// Package contracts embeds the repository's shared contract files that Go code
// reads at runtime. Each file is the one authoritative definition; no Go
// constant copies its rows.
package contracts

import _ "embed"

// MCPRemoteReviewed is contracts/mcp-remote-reviewed.json: the reviewed remote
// MCP tools and their read/write/destructive risk.
//
//go:embed mcp-remote-reviewed.json
var MCPRemoteReviewed []byte
