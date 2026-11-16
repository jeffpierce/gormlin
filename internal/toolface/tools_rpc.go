// Gormlin-native; nothing ported.
//
// tools_rpc.go is the hand-written JSON-RPC face of tools/list and tools/call:
// the wire shapes and two thin wrappers over advertised (tools_list.go) and
// the call pipeline (tools_call.go). Everything protocol-independent lives
// there; this file only decodes params and encodes the hand-written envelope,
// and goes away with rpc.go when the faces are served by the SDK server.
package toolface

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// ToolsCallParams is the tools/call request's params member.
type ToolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolsListResult is the tools/list wire result.
type ToolsListResult struct {
	Tools []ToolDescriptor `json:"tools"`
}

// ToolDescriptor is one served tool. InputSchema is passed through verbatim.
type ToolDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// handleToolsList serves advertised as the hand-written wire result.
func (s *Server) handleToolsList(ctx context.Context, id json.RawMessage) *rpcResponse {
	definitions, err := s.advertised(ctx)
	if err != nil {
		var wire *jsonrpc.Error
		if errors.As(err, &wire) {
			return errorResponse(id, int(wire.Code), wire.Message)
		}
		return errorResponse(id, codeInternalError, err.Error())
	}
	descriptors := make([]ToolDescriptor, 0, len(definitions))
	for _, def := range definitions {
		descriptors = append(descriptors, ToolDescriptor{
			Name:        def.Name,
			Description: def.Description,
			InputSchema: def.InputSchema,
		})
	}
	return resultResponse(id, ToolsListResult{Tools: descriptors})
}

// handleToolsCall runs one tools/call through the call pipeline. It is runCall
// split at the one point this envelope needs: the close tracker is entered
// before the params are decoded, and released after the result is mapped, so
// a call during an application close is refused before its params are read
// and the mapping (clamp and spill) still counts as part of the call.
func (s *Server) handleToolsCall(ctx context.Context, id json.RawMessage, rawParams json.RawMessage) *rpcResponse {
	owned, release, refused := s.beginFaceCall(ctx)
	if refused != nil {
		return s.callResponse(id, *refused)
	}
	defer release()
	var params ToolsCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return errorResponse(id, codeInvalidParams, "could not parse tools/call params: "+err.Error())
	}
	return s.callResponse(id, s.dispatchCall(owned, params.Name, params.Arguments))
}

// callResponse encodes one call outcome: a protocol error as a JSON-RPC
// error, the face's own sentence as one verbatim text block, and a tool's
// result through the result mapping.
func (s *Server) callResponse(id json.RawMessage, outcome callOutcome) *rpcResponse {
	if outcome.protoErr != nil {
		return errorResponse(id, int(outcome.protoErr.Code), outcome.protoErr.Message)
	}
	if outcome.faceText {
		return resultResponse(id, ToolsCallResult{
			IsError: outcome.result.IsError,
			Content: []ContentBlock{textBlock(outcome.result.Content)},
		})
	}
	return resultResponse(id, s.toolResultCallResult(outcome.family, outcome.result))
}
