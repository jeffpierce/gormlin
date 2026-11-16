// Gormlin-native; nothing ported.
//
// face_mcp_middleware.go is the face's receiving and sending middleware around
// the SDK server. Receiving: the tool set is reconciled with the role before
// tools/list and tools/call; a tools/call for a name the face does not
// advertise still reaches the call path (a retained legacy family name
// dispatches, anything else is refused there naming the face); a legacy
// initialize answer says listChanged false; a listen stream that asked for tool
// list changes is counted while open, which is what runs the role watch; and
// every request leaves a debug record of its protocol and client, with one
// receipt per distinct client.
// Sending: a tools/list_changed notification leaves the face only on a
// subscriptions/listen stream, never toward a client told listChanged false.
package toolface

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	methodToolsList           = "tools/list"
	methodToolsCall           = "tools/call"
	methodInitialize          = "initialize"
	methodSubscriptionsListen = "subscriptions/listen"
	notificationToolsChanged  = "notifications/tools/list_changed"
)

func (s *Server) receivingMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		var result mcp.Result
		var err error
		switch method {
		case methodToolsList:
			if err = s.reconcileTools(ctx, method); err != nil {
				s.logRoleUnavailable(method, err)
			} else {
				result, err = next(ctx, method, req)
			}
		case methodToolsCall:
			// A role that cannot be read is refused inside the call path, as a
			// result naming the face and one record of the cause, so a failed
			// read here only leaves the served set as it was.
			_ = s.reconcileTools(ctx, method)
			result, err = s.routeToolsCall(ctx, method, req, next)
		case methodSubscriptionsListen:
			// The SDK holds the stream open inside next; while it is open the
			// role watch runs (face_mcp_watch.go).
			release := s.watch.listening(req)
			result, err = func() (mcp.Result, error) {
				defer release()
				return next(ctx, method, req)
			}()
		default:
			result, err = next(ctx, method, req)
		}
		if method == methodInitialize && err == nil {
			result = withoutListChanged(result)
		}
		s.noteClient(method, req, result)
		return result, err
	}
}

// routeToolsCall sends an advertised name through the SDK's own tools/call and
// any other name straight to the face's handler, which dispatches a retained
// legacy name and refuses an unknown one with the face named.
func (s *Server) routeToolsCall(ctx context.Context, method string, req mcp.Request, next mcp.MethodHandler) (mcp.Result, error) {
	call, ok := req.(*mcp.CallToolRequest)
	if !ok || (call.Params != nil && s.isAdvertised(call.Params.Name)) {
		return next(ctx, method, req)
	}
	result, err := s.callTool(ctx, call)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// withoutListChanged answers a legacy initialize with listChanged false: such a
// client has no stream this stateless face can push a notification on, so it is
// not promised one. It sees an edited role's tools when it lists again.
func withoutListChanged(result mcp.Result) mcp.Result {
	init, ok := result.(*mcp.InitializeResult)
	if !ok || init.Capabilities == nil || init.Capabilities.Tools == nil {
		return result
	}
	capabilities := *init.Capabilities
	capabilities.Tools = &mcp.ToolCapabilities{}
	init.Capabilities = &capabilities
	return init
}

func (s *Server) sendingMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == notificationToolsChanged {
			params, ok := req.GetParams().(*mcp.ToolListChangedParams)
			if !ok || params == nil || params.Meta[mcp.MetaKeySubscriptionID] == nil {
				s.log().Debug("tools/list_changed withheld: the client has no listen stream and was told listChanged false")
				return nil, nil
			}
		}
		return next(ctx, method, req)
	}
}

// requestIdentity is what every SDK server request reports about its client:
// from the request's own _meta under a current revision, from the initialize
// handshake (or the stateless default) under a legacy one.
type requestIdentity interface {
	ProtocolVersion() string
	ClientInfo() *mcp.Implementation
	ClientCapabilities() *mcp.ClientCapabilities
	GetExtra() *mcp.RequestExtra
}

// protocolNotStated is recorded for a request that names no protocol version.
// An older client states its version only in initialize, a separate POST this
// stateless face does not tie to the ones after it; a request without the
// Mcp-Protocol-Version header is served by the SDK under 2025-03-26 rules, as
// the MCP specification directs. That is the server's assumption, not the
// client's version, so it is never recorded as one.
const protocolNotStated = "not stated"

// statedProtocol is the protocol version a request itself states: the
// negotiated version for a current revision (its _meta, which the SDK requires
// to equal the header), the header's version for an older one, or
// protocolNotStated when the request carries no header.
func statedProtocol(id requestIdentity) string {
	if extra := id.GetExtra(); extra != nil && extra.Header != nil && extra.Header.Get("Mcp-Protocol-Version") == "" {
		return protocolNotStated
	}
	return id.ProtocolVersion()
}

// noteClient leaves a debug record for every request and one receipt per
// distinct (client, client version, protocol) this face process has served.
// For initialize the protocol is the negotiated one, not the one requested.
func (s *Server) noteClient(method string, req mcp.Request, result mcp.Result) {
	id, ok := req.(requestIdentity)
	if !ok {
		return
	}
	protocol := statedProtocol(id)
	if init, ok := result.(*mcp.InitializeResult); ok {
		protocol = init.ProtocolVersion
	}
	name, version := "", ""
	if info := id.ClientInfo(); info != nil {
		name, version = info.Name, info.Version
	}
	agent := ""
	if extra := id.GetExtra(); extra != nil && extra.Header != nil {
		agent = clip(extra.Header.Get("User-Agent"))
	}
	capabilities := capabilityKeys{id.ClientCapabilities()}
	s.log().Debug("mcp request", "method", method, "protocol", protocol, "era", protocolEra(protocol),
		"client", name, "client_version", version, "capabilities", capabilities, "user_agent", agent)
	if s.seen.first("client|" + name + "|" + version + "|" + protocol) {
		s.log().Info("tool face client seen", "receipt", true, "client", nameOrUnnamed(name),
			"client_version", version, "protocol", protocol, "era", protocolEra(protocol), "method", method,
			"capabilities", capabilities, "user_agent", agent)
	}
}

func nameOrUnnamed(name string) string {
	if name == "" {
		return "unnamed"
	}
	return name
}

// capabilityKeys renders a client's capability names, sorted, only when a
// record that carries it is actually written.
type capabilityKeys struct{ capabilities *mcp.ClientCapabilities }

func (c capabilityKeys) LogValue() slog.Value {
	if c.capabilities == nil {
		return slog.StringValue("")
	}
	raw, err := json.Marshal(c.capabilities)
	var object map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &object) != nil {
		return slog.StringValue("unreadable")
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return slog.StringValue(strings.Join(keys, ","))
}
