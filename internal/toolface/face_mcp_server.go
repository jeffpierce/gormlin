// Gormlin-native; nothing ported.
//
// face_mcp_server.go builds the one MCP SDK server a face serves through and
// the SDK's streamable-HTTP handler in front of it. The SDK owns the protocol:
// version negotiation across every revision it supports, server/discover,
// per-request _meta and Mcp-* header validation, result envelopes, and the
// subscriptions/listen stream. The face keeps what makes it a Gormlin face:
// the outer HTTP gate and body bound (listener.go), the tool set its role
// admits (face_mcp_tools.go), the per-client receipts (face_mcp_middleware.go),
// the cancel bridge for older clients (face_cancel_bridge.go), and the call
// pipeline itself (tools_call.go).
package toolface

import (
	"log/slog"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// moduleSDK carries the SDK's own records (session connects, transport
// warnings, protocol refusals it logs). It is a dotted descendant of
// palace.toolface, so `--debug=palace.toolface` or `--debug=palace` selects it
// with no registration; its warnings and errors pass without any selection.
const moduleSDK = moduleMCP + ".sdk"

// newMCPServer builds this face's SDK server. Capabilities are explicit, so the
// SDK's default logging capability is not advertised: a face offers tools and
// their list-changed notification and nothing else. A client that negotiates
// through initialize is told listChanged false (face_mcp_middleware.go),
// because a stateless face has no channel to push it on for that client.
func (s *Server) newMCPServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: s.opts.Name, Version: s.opts.Version}, &mcp.ServerOptions{
		Instructions: s.opts.Instructions,
		Logger:       s.sdkLog(),
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
	})
	// Added after the SDK's own middleware, so this one runs first.
	server.AddReceivingMiddleware(s.receivingMiddleware)
	server.AddSendingMiddleware(s.sendingMiddleware)
	return server
}

// newSDKHandler is the SDK's streamable-HTTP handler in stateless mode: every
// POST is its own short session, no Mcp-Session-Id is issued or read, so a
// client never meets "session not found" after Gormlin restarts. JSONResponse
// answers each request with one application/json body (subscriptions/listen is
// always an event stream). PropagateRequestCancellation ends a current-revision
// call when its POST ends; the bridge does the same for older revisions.
func (s *Server) newSDKHandler() http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp }, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          s.opts.MaxBodyBytes,
		Logger:                       s.sdkLog(),
	})
}

func (s *Server) sdkLog() *slog.Logger {
	return s.opts.Log.With(seam.LogKeyModule, moduleSDK, "face", s.opts.Label)
}

// closeSessions asks every open SDK session to close and does not wait. A
// session is one in-flight request: closing a subscriptions/listen session
// ends its stream at once, and closing a tool call's session lets the call
// finish within the stop's grace period. Waiting here would hold a stop for as
// long as the slowest call, which is what the stop's bound exists to prevent.
func (s *Server) closeSessions() int {
	closed := 0
	for session := range s.mcp.Sessions() {
		closed++
		go func(session *mcp.ServerSession) { _ = session.Close() }(session)
	}
	return closed
}
