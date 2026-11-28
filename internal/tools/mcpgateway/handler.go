package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/mcpcatalog"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type MapResult func(context.Context, seam.MCPCallResult) (tools.ToolResult, error)

type Deps struct {
	Gateway    seam.MCPGateway
	MapResult  MapResult
	ReadResult func(context.Context, seam.ToolResultReadRequest) (seam.ToolResultReadReply, error)
	// Config is the settings authority Admin saves through; add, update and
	// remove send it one per-item mcp_server patch.
	Config seam.ConfigControl
	Log    *slog.Logger
}

type request struct {
	Action      string                      `json:"action"`
	ServerName  string                      `json:"server_name,omitempty"`
	Server      string                      `json:"server,omitempty"`
	Offset      *int                        `json:"offset,omitempty"`
	Refresh     bool                        `json:"refresh,omitempty"`
	Tool        string                      `json:"tool,omitempty"`
	Prompt      string                      `json:"prompt,omitempty"`
	URI         string                      `json:"uri,omitempty"`
	Arguments   json.RawMessage             `json:"arguments,omitempty"`
	Artifact    *seam.ToolResultArtifactRef `json:"artifact,omitempty"`
	OffsetBytes *int64                      `json:"offset_bytes,omitempty"`
	MaxBytes    *int                        `json:"max_bytes,omitempty"`
	// ServerConfig is the Admin form row for add and update.
	ServerConfig json.RawMessage `json:"server_config,omitempty"`
}

func Register(registry *tools.Registry, deps Deps) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(deps))
	}
}

func Handler(deps Deps) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		req, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if req.Action != "read_result" && deps.Gateway == nil {
			return tools.ToolResult{}, errors.New("external MCP gateway is unavailable")
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, err
		}
		var value any
		switch req.Action {
		case "status":
			states, callErr := deps.Gateway.Status(ctx)
			if callErr != nil {
				return tools.ToolResult{}, callErr
			}
			value = seam.MCPStatusReply{Servers: states, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		case "enable", "disable", "reconnect":
			if req.ServerName == "" {
				return tools.ToolResult{}, errors.New("server_name is required")
			}
			var state seam.MCPServerState
			switch req.Action {
			case "enable":
				state, err = deps.Gateway.Enable(ctx, req.ServerName)
			case "disable":
				state, err = deps.Gateway.Disable(ctx, req.ServerName)
			default:
				state, err = deps.Gateway.Reconnect(ctx, req.ServerName)
			}
			if err != nil {
				return tools.ToolResult{}, err
			}
			value = state
		case "list_tools":
			if req.Server == "" {
				return tools.ToolResult{}, errors.New("server is required")
			}
			offset := 0
			if req.Offset != nil {
				offset = *req.Offset
			}
			if offset < 0 {
				return tools.ToolResult{}, errors.New("offset must be nonnegative")
			}
			descriptors, callErr := deps.Gateway.Catalog(ctx, req.Server, req.Refresh)
			if callErr != nil {
				return tools.ToolResult{}, callErr
			}
			page, pageErr := mcpcatalog.Page(req.Server, descriptors, offset)
			if pageErr != nil {
				return tools.ToolResult{}, pageErr
			}
			value = page
			if offset == 0 {
				value = withInstructions(ctx, deps.Gateway, page)
			}
		case "call":
			if req.Server == "" || req.Tool == "" {
				return tools.ToolResult{}, errors.New("server and tool are required")
			}
			if deps.MapResult == nil {
				return tools.ToolResult{}, errors.New("MCP result rendering is unavailable")
			}
			if !isObject(req.Arguments) {
				return tools.ToolResult{}, errors.New("arguments must be a JSON object")
			}
			result, callErr := deps.Gateway.Call(ctx, req.Server, req.Tool, append(json.RawMessage(nil), req.Arguments...))
			if callErr != nil {
				// The gateway cannot tell whether the server ran the tool (an
				// uncorrelated or stopped reply), so the effect is unknown
				// unless the client's error says it never sent the call.
				return tools.ToolResult{}, tools.WithUncertainEffect(callErr)
			}
			mapped, mapErr := deps.MapResult(ctx, result)
			if mapErr != nil {
				// The server answered; what it did is known only to it.
				return mapped, tools.WithUncertainEffect(mapErr)
			}
			appendHostNotes(&mapped, result.Notes)
			return mapped, nil
		case "read_result":
			if deps.ReadResult == nil {
				return tools.ToolResult{}, errors.New("MCP result artifact reader is unavailable")
			}
			if req.Artifact == nil || req.OffsetBytes == nil || req.MaxBytes == nil {
				return tools.ToolResult{}, errors.New("artifact, offset_bytes and max_bytes are required")
			}
			if *req.OffsetBytes < 0 || *req.MaxBytes < 1 || *req.MaxBytes > 65536 {
				return tools.ToolResult{}, errors.New("read_result requires offset_bytes >= 0 and max_bytes between 1 and 65536")
			}
			reply, readErr := deps.ReadResult(ctx, seam.ToolResultReadRequest{Artifact: *req.Artifact, OffsetBytes: *req.OffsetBytes, MaxBytes: *req.MaxBytes})
			if readErr != nil {
				return tools.ToolResult{}, readErr
			}
			value = reply
		default:
			if configActions[req.Action] {
				return handleServerConfig(ctx, deps, req)
			}
			if contentActions[req.Action] {
				return handleContent(ctx, deps, req)
			}
			return tools.ToolResult{}, fmt.Errorf("unsupported MCP action %q", req.Action)
		}
		return tools.JSONResult(value)
	}
}

func decode(raw json.RawMessage) (request, error) {
	var req request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return req, fmt.Errorf("invalid MCP request: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return req, errors.New("MCP request has trailing data")
	}
	if req.Action == "" {
		return req, errors.New("action is required")
	}
	return req, nil
}

func isObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}
