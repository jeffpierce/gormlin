package main

import "github.com/jeffpierce/gormlin/internal/seam"

// SetStateChangeSink makes the external MCP clients a pushed-state source: the bridge hands every source its sink
// once the router publishes (bridge.StateSource), and the manager pushes topic mcp.status through it whenever a
// server's state, tools or subscriptions change (internal/mcpclient/status_push.go).
func (c *externalMCPClients) SetStateChangeSink(sink seam.StateChangeSink) {
	c.manager.SetStateChangeSink(sink)
}
