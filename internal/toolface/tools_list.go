// ported from gormlin-app internal/mcp/server/tools_list.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the served set is W's tools-contract registry, whose
// Definitions() is ALREADY name-sorted and already carries the marshalled
// InputSchema, so the quarry's registration-order walk over Tool.Name()/
// Description()/Schema() plus its dynamic tool source become one call; the
// drop branch therefore fires on an InputSchema that is not valid JSON rather
// than on a Schema() that will not marshal, which is the same defect one step
// earlier in W's pipeline. TrimDescription is carried here from the quarry's
// describe.go, whose ticket-125 finding this file states.
// divergences: R28 the manifest folds describe.go into this file, so the
// no-trim finding and the unused-but-kept TrimDescription utility live here
// rather than in a second file. The served order is name-sorted, not
// registration order, because tools-contract.v1.md owns that order in W and
// this face serves it verbatim; the ported test's order assertion is updated
// to the contract's order and says so.
package toolface

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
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
	return s.opts.Registry.Definitions()
}

// handleToolsList serves each exposed family's registered descriptor whole.
//
// Descriptions are served WHOLE, unmodified. This package's quarry
// predecessor trimmed every description to a 2000-byte budget on the
// unverified claim that Claude Code truncates MCP tool descriptions at 2KB —
// see TrimDescription's comment below for the ticket-125 finding: no citation,
// no test against a real client, and confirmed damage (a real tool's served
// manual losing a whole documented action) once measured against the actual
// registered set. Nothing here truncates a served description.
//
// Pagination (cursor/nextCursor) is deliberately not implemented: the served
// set is a handful of Palace families, nowhere near needing pages, and a
// client-supplied cursor is ignored, which per spec returns the full
// single-page list again.
func (s *Server) handleToolsList(id json.RawMessage) *rpcResponse {
	registered := s.ServedTools()
	descriptors := make([]ToolDescriptor, 0, len(registered))
	for _, def := range registered {
		if !json.Valid(def.InputSchema) {
			// A definition whose schema is not valid JSON is a programming
			// error in its family. Skip it — do not fail the whole list —
			// because turning one bad tool into a hard failure would deny
			// every tool to the client. Unlike a silent `continue`, drop it
			// LOUDLY: log at ERROR naming the tool, and count it so a test
			// can assert this fired instead of eyeballing log text.
			s.log().Error("tool dropped from tools/list: InputSchema is not valid JSON",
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

// TrimDescription is a boundary-safe truncation utility, kept and deliberately
// UNUSED.
//
// Ticket #125 (quarry describe.go): this function used to trim every served
// tool description to a 2000-byte budget, on the claim "Claude Code truncates
// MCP tool descriptions at 2KB" stated as fact in that file's own comment and
// repeated in two more places. The claim was never established: one commit
// introduced it, nothing cited a spec section, a changelog or a measurement,
// and no test drove a real client to observe a 2KB cut. Measured 2026-08-01
// against the quarry's real registered set, 9 of 14 descriptions exceeded 2000
// bytes and simulating the trim on palace_graph's real description cut at byte
// 1506 — after the "unlink" action block and before "edges" began, deleting a
// whole documented action out of the served manual.
//
// It is kept as a general-purpose cut — paragraph boundary, then line
// boundary, then a rune-safe hard cut — for the day a real, CITED external
// limit turns up. Whoever wires it back in records that citation here rather
// than reasserting the old sentence.
func TrimDescription(desc string, max int) string {
	if max <= 0 || len(desc) <= max {
		return desc
	}
	head := desc[:max]

	// Prefer a paragraph boundary, but only when it does not throw away more
	// than half the budget — a description whose first paragraph is tiny
	// should keep trailing whole lines instead.
	if idx := strings.LastIndex(head, "\n\n"); idx >= max/2 {
		return strings.TrimRight(head[:idx], "\n")
	}
	if idx := strings.LastIndex(head, "\n"); idx >= max/2 {
		return strings.TrimRight(head[:idx], "\n")
	}

	// Hard cut: back up to a rune boundary so this never emits split UTF-8.
	cut := max
	for cut > 0 && (head[cut-1]&0xC0) == 0x80 {
		cut--
	}
	for cut > 0 && head[cut-1] >= 0xC0 {
		cut--
	}
	return head[:cut]
}
