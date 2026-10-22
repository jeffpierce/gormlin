// ported from gormlin-app internal/mcp/server/initialize.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the handshake's wire types came from the quarry's parent
// internal/mcp package, which W does not have, so the initialize request and
// result shapes are declared here beside the handler that is their only
// reader. The protocol version set is unchanged.
// divergences: none.
package toolface

import "encoding/json"

// latestProtocolVersion is the newest MCP revision this face implements. It is
// offered whenever a client requests a version this face does not recognize
// (per spec: "respond with the latest version it supports"), rather than
// failing the handshake.
const latestProtocolVersion = "2025-06-18"

// supportedProtocolVersions are echoed back verbatim when requested. This face
// is stateless and tools-only, so every listed revision is served
// identically; the set exists to accept older clients without claiming
// versions it has never seen.
var supportedProtocolVersions = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

// InitializeParams is the client's half of the handshake. Everything past
// protocolVersion is accepted and ignored: client capabilities are irrelevant
// to a tools-only face.
type InitializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

// InitializeResult is this face's half of the handshake.
type InitializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	Capabilities    Capabilities `json:"capabilities"`
	ServerInfo      ServerInfo   `json:"serverInfo"`
	Instructions    string       `json:"instructions,omitempty"`
}

// Capabilities advertises exactly one capability: tools.
type Capabilities struct {
	Tools *ToolsCapability `json:"tools,omitempty"`
}

// ToolsCapability is advertised without listChanged: the served set is fixed
// by this face's configuration, and the face never pushes a notification.
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// ServerInfo names this face to the client.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// handleInitialize negotiates the protocol version and advertises the tools
// capability.
func (s *Server) handleInitialize(id json.RawMessage, params json.RawMessage) *rpcResponse {
	var p InitializeParams
	if len(params) > 0 {
		// A malformed initialize still gets a best-effort handshake: failing
		// hard here would brick the connection over a field this face was
		// going to ignore anyway.
		_ = json.Unmarshal(params, &p)
	}

	version := latestProtocolVersion
	if supportedProtocolVersions[p.ProtocolVersion] {
		version = p.ProtocolVersion
	}

	return resultResponse(id, InitializeResult{
		ProtocolVersion: version,
		Capabilities:    Capabilities{Tools: &ToolsCapability{}},
		ServerInfo:      ServerInfo{Name: s.opts.Name, Version: s.opts.Version},
		Instructions:    s.opts.Instructions,
	})
}
