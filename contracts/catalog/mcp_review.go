package catalog

import _ "embed"

// MCPRemoteReviewed is mcp-remote-reviewed.v1.json: the reviewed remote MCP
// tools and their read/write/destructive risk. Its rows are the one
// definition; no Go constant copies them.
//
//go:embed mcp-remote-reviewed.v1.json
var MCPRemoteReviewed []byte
