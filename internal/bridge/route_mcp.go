package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/mcpcatalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaMCPStatus  = seam.SchemaMCPStatus
	SchemaMCPControl = seam.SchemaMCPControl
	SchemaMCPCatalog = seam.SchemaMCPCatalog
)

func init() {
	for _, schema := range []string{SchemaMCPStatus, SchemaMCPCatalog} {
		schemaTable[KindQuery][schema] = struct{}{}
	}
	schemaTable[KindCommand][SchemaMCPControl] = struct{}{}
	for _, schema := range []string{SchemaMCPStatus, SchemaMCPControl, SchemaMCPCatalog} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeForMCP(schema string) routeHandler {
	switch schema {
	case SchemaMCPStatus, SchemaMCPControl, SchemaMCPCatalog:
		return r.routeMCP
	}
	return nil
}

func (r *Router) routeMCP(env Envelope, deps Deps, log *slog.Logger) {
	if deps.MCPGateway == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "External MCP connections are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	// Connections have their own independent lifetimes. This diagnostic lane
	// waits only for this explicit observation/control action, never for chat.
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		body, err := mcpBridgeRequest(ctx, env, deps.MCPGateway)
		if err != nil {
			log.Warn("MCP operator request failed", "module", string(seam.ModuleMCPClient),
				"schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func mcpBridgeRequest(ctx context.Context, env Envelope, gateway seam.MCPGateway) (any, error) {
	switch env.SchemaVersion {
	case SchemaMCPStatus:
		var request struct{}
		if err := decodeMCPBridge(env.Payload, &request); err != nil {
			return nil, err
		}
		servers, err := gateway.Status(ctx)
		if err != nil {
			return nil, err
		}
		return seam.MCPStatusReply{Servers: servers, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
	case SchemaMCPControl:
		var request seam.MCPControlRequest
		if err := decodeMCPBridge(env.Payload, &request); err != nil {
			return nil, err
		}
		switch request.Action {
		case seam.MCPActionEnable:
			return gateway.Enable(ctx, request.ServerName)
		case seam.MCPActionDisable:
			return gateway.Disable(ctx, request.ServerName)
		case seam.MCPActionReconnect:
			return gateway.Reconnect(ctx, request.ServerName)
		default:
			return nil, errors.New("MCP connection control requires enable, disable, or reconnect.")
		}
	case SchemaMCPCatalog:
		var request seam.MCPCatalogRequest
		if err := decodeMCPBridge(env.Payload, &request); err != nil {
			return nil, err
		}
		if request.Offset < 0 {
			return nil, errors.New("MCP catalog offset must be nonnegative.")
		}
		catalog, err := gateway.Catalog(ctx, request.Server, request.Refresh)
		if err != nil {
			return nil, err
		}
		return mcpcatalog.Page(request.Server, catalog, request.Offset)
	}
	return nil, errors.New("Unknown MCP operator request.")
}

func decodeMCPBridge(raw []byte, target any) error {
	if len(raw) > 8<<10 {
		return errors.New("MCP operator request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("MCP operator request fields are invalid.")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("MCP operator request contains trailing JSON.")
	}
	return nil
}
