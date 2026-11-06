// Package ms365mcp is the Teams preset for Gormlin's external MCP servers: a
// pinned release of Softeria's ms-365-mcp-server (MIT) installed from an
// embedded lockfile outside the data root, run as an ordinary sandboxed stdio
// server, with sign-in done by a host-run helper so it opens the system
// browser. The server keeps its own MSAL token cache (AES-256-GCM, key file
// beside it, permission 0600 on POSIX); Gormlin never reads, copies or logs a
// token, code or cache byte. Receipts log under module mcp.ms365.
package ms365mcp
