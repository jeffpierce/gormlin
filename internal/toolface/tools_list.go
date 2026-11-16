// ported from the earlier implementation's MCP server.
// ported 2026-09-21
// seam adaptation: the served set is Gormlin's tools-contract registry, whose
// Definitions() is ALREADY name-sorted and already carries the marshalled
// InputSchema, so the earlier registration-order walk over Tool.Name()/
// Description()/Schema() plus its dynamic tool source become one call; the
// drop branch therefore fires on an InputSchema that cannot be served rather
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
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
)

// ServedTools returns the definitions this face currently serves, in the exact
// order tools/list reports them. Exported so a consumer that needs the
// served set (a diagnostics dump, an Admin readback) derives it from the ACTUAL
// served set rather than a second hand-maintained list that could drift.
func (s *Server) ServedTools() []tools.ToolDefinition {
	return servedDefinitions(s.familiesNow().registry)
}

func servedDefinitions(registry *tools.Registry) []tools.ToolDefinition {
	if registry == nil {
		return nil
	}
	return toolspalace.ModelFacingDefinitions(registry.Definitions())
}

// advertised is the tool list this face offers right now, with no protocol
// envelope in it, so any transport can serve it: the served set, less any
// definition whose schema cannot be served, narrowed to the face's role
// (re-read for every list, so an edit to the role applies at once), in the
// registry's name order.
//
// Descriptions are served WHOLE, unmodified, and a schema the role does not
// narrow is served verbatim. This package's earlier predecessor trimmed every
// description to a 2000-byte budget on the unverified claim that Claude Code
// truncates MCP tool descriptions at 2KB; the trim was found unsupported and
// harmful (a real tool's served manual lost a whole documented action), so no
// truncation exists here.
//
// Pagination (cursor/nextCursor) is the MCP SDK's, in pages of 1000; the served
// set is a handful of Palace families, so a list is always one page.
//
// The served families are read once, so the role is resolved against the same
// registry the list is built from even while a families edit swaps it.
//
// A failure is a *jsonrpc.Error with the internal-error code; the caller
// records it (logRoleUnavailable), so one request leaves one record.
func (s *Server) advertised(ctx context.Context) ([]tools.ToolDefinition, error) {
	served := s.familiesNow()
	admitted, err := s.admitted(ctx, served.registry)
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError,
			Message: "tool face could not resolve the tools its role grants: " + err.Error()}
	}
	// Unservable schemas leave first, so one defective family neither fails
	// the role narrowing for every other tool nor reaches the client.
	narrowed, err := admitted.FilterDefinitions(s.servableDefinitions(servedDefinitions(served.registry)))
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError,
			Message: "tool face could not narrow its tools to its role: " + err.Error()}
	}
	s.log().Debug("tool face advertised set read", "tools", len(narrowed), "families", served.families)
	return narrowed, nil
}

// servableDefinitions drops every definition whose schema cannot be served.
// Such a definition is a programming error in its family. It is skipped — the
// whole list is not failed — because turning one bad tool into a hard failure
// would deny every tool to the client, and a client that receives it rejects
// the whole list. It is dropped LOUDLY: a warning naming the tool and the
// cause, and a counter (SchemaMarshalDrops) a test or an operator can read.
func (s *Server) servableDefinitions(defs []tools.ToolDefinition) []tools.ToolDefinition {
	kept := make([]tools.ToolDefinition, 0, len(defs))
	for _, def := range defs {
		defect := schemaDefect(def.InputSchema)
		if defect == "" {
			kept = append(kept, def)
			continue
		}
		total := s.drops.Add(1)
		s.log().Warn("tool dropped from tools/list: its input schema cannot be served", "receipt", true,
			"effect", "tool_not_offered", "tool", def.Name, "cause", defect,
			"schema_bytes", len(def.InputSchema), "schema_drops_total", total)
	}
	return kept
}

// schemaDefect says why an input schema cannot be served, or "" when it can.
// MCP requires a tool's input schema to be a JSON object whose top-level
// "type" is "object"; the SDK server refuses to register anything else.
func schemaDefect(schema json.RawMessage) string {
	if !json.Valid(schema) {
		return "the schema is not valid JSON"
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(schema, &object); err != nil || object == nil {
		return "the schema is not a JSON object"
	}
	raw, ok := object["type"]
	if !ok {
		return `the schema has no top-level "type"`
	}
	var kind string
	if json.Unmarshal(raw, &kind) != nil || kind != "object" {
		return fmt.Sprintf(`the schema's top-level "type" is %.40s, not "object"`, string(raw))
	}
	return ""
}
