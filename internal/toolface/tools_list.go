// ported from the earlier implementation's MCP server.
// ported 2026-09-21
// seam adaptation: the served set is Gormlin's tools-contract registry, whose
// Definitions() is ALREADY name-sorted and already carries the marshalled
// InputSchema, so the earlier registration-order walk over Tool.Name()/
// Description()/Schema() plus its dynamic tool source become one call; the
// drop branch therefore fires on an InputSchema that is not valid JSON rather
// than on a Schema() that will not marshal, which is the same defect one step
// earlier in Gormlin's pipeline.
// divergences: the served order is name-sorted, not
// registration order, because the tools registry owns that order here and
// this face serves it verbatim; the ported test's order assertion is updated
// to that order and says so.
package toolface

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
)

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

// ServedTools returns the definitions this face currently serves, in the exact
// order handleToolsList reports them. Exported so a consumer that needs the
// served set (a diagnostics dump, an Admin readback) derives it from the ACTUAL
// served set rather than a second hand-maintained list that could drift.
func (s *Server) ServedTools() []tools.ToolDefinition {
	if s.opts.Registry == nil {
		return nil
	}
	return toolspalace.ModelFacingDefinitions(s.opts.Registry.Definitions())
}

// handleToolsList serves each exposed family's registered descriptor whole.
//
// Descriptions are served WHOLE, unmodified. This package's earlier
// predecessor trimmed every description to a 2000-byte budget on the
// unverified claim that Claude Code truncates MCP tool descriptions at 2KB —
// Ticket-125 found the trim unsupported and harmful (a real tool's served
// manual lost a whole documented action), so no truncation exists here.
//
// Pagination (cursor/nextCursor) is deliberately not implemented: the served
// set is a handful of Palace families, nowhere near needing pages, and a
// client-supplied cursor is ignored, which per spec returns the full
// single-page list again.
func (s *Server) handleToolsList(ctx context.Context, id json.RawMessage) *rpcResponse {
	admitted, err := s.admitted(ctx)
	if err != nil {
		return errorResponse(id, codeInternalError, "tool face could not resolve the tools its role grants: "+err.Error())
	}
	registered, err := admitted.FilterDefinitions(s.ServedTools())
	if err != nil {
		return errorResponse(id, codeInternalError, "tool face could not narrow its tools to its role: "+err.Error())
	}
	descriptors := make([]ToolDescriptor, 0, len(registered))
	for _, def := range registered {
		if !json.Valid(def.InputSchema) {
			// A definition whose schema is not valid JSON is a programming
			// error in its family. Skip it — do not fail the whole list —
			// because turning one bad tool into a hard failure would deny
			// every tool to the client. Unlike a silent `continue`, drop it
			// LOUDLY: log at ERROR naming the tool, and count it so a test
			// can assert this fired instead of eyeballing log text.
			s.log().Error("tool dropped from tools/list: InputSchema is not valid JSON", "effect", "tool_not_offered",
				"tool", def.Name, "schema_bytes", len(def.InputSchema))
			s.drops.Add(1)
			continue
		}
		descriptors = append(descriptors, ToolDescriptor{
			Name:        def.Name,
			Description: def.Description,
			InputSchema: def.InputSchema,
		})
	}
	s.log().Debug("tools/list served", "tools", len(descriptors), "families", s.opts.Families)
	return resultResponse(id, ToolsListResult{Tools: descriptors})
}
