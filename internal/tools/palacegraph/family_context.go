package palacegraph

// family_context.go — the `context` and `expand` action arms of palace_graph.
// Same header as family.go; split at a function boundary for CLAUDE.md's 300-line
// bound.
//
// W-native; no quarry provenance. The quarry exposed neither action as a tool.
//
// One decision is recorded here because a reader would otherwise have to infer
// it: neither arm recomputes, renames or summarises a single field of the seam
// reply. contracts/catalog/palace-crosslink.v1.md requires exact provenance and
// exact completeness answers — NodeCap is reported so nobody re-derives it,
// Truncated is "the only answer to whether the result was complete", and
// OmittedNodesLowerBound travels beside OmittedNodes — so the reply is carried
// verbatim and the provenance block beside it is copied from the reply's own
// Generation rather than composed. A second spelling of any of those numbers is
// how two surfaces come to disagree about one Generation.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// contextProvenance is the exact database and revision provenance the contract's
// "Query, follow and face" requires beside tool output. Every field is copied from
// the reply's own Generation; none is derived.
type contextProvenance struct {
	Database      string `json:"database"`
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	GraphRevision uint64 `json:"graph_revision"`
	ObservedAt    string `json:"observed_at"`
}

type contextResult struct {
	Context       seam.PalaceGraphContextReply `json:"context"`
	Provenance    contextProvenance            `json:"provenance"`
	UntrustedData bool                         `json:"untrusted_data"`
}

type expandResult struct {
	Expansion     seam.PalaceGraphExpandReply `json:"expansion"`
	Provenance    contextProvenance           `json:"provenance"`
	UntrustedData bool                        `json:"untrusted_data"`
}

// contextAction answers `context`. A nil service refuses with
// ERR-ROUTE-UNAVAILABLE and a named cause — never an empty neighborhood, because
// "this host cannot read graph context" and "this memory has no neighbors" are
// opposite facts.
func contextAction(ctx context.Context, service seam.PalaceGraphContextService, arguments []byte) (tools.ToolResult, error) {
	p, err := decodeContext(arguments)
	if err != nil {
		return tools.ToolResult{}, err
	}
	p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
	if p.Database == "" {
		return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
	}
	req, describeErr := describeContext(p)
	if err := authorize(ctx, req, describeErr); err != nil {
		return tools.ToolResult{}, err
	}
	if service == nil {
		return tools.ToolResult{}, graphContextUnavailable()
	}
	reply, callErr := service.GraphContext(ctx, p.query())
	if callErr != nil {
		return tools.ToolResult{}, serviceError(callErr)
	}
	return boundedJSON(contextResult{Context: reply,
		Provenance: contextProvenanceOf(reply.Generation, reply.ObservedAt), UntrustedData: true})
}

// expandAction answers `expand`. The two caps are the caller's explicit numbers
// and are passed through as pointers: the service refuses an absent cap with its
// own typed cause, because defaulting one would put a number the caller never
// chose into a bounded walk.
func expandAction(ctx context.Context, service seam.PalaceGraphContextService, arguments []byte) (tools.ToolResult, error) {
	p, err := decodeExpand(arguments)
	if err != nil {
		return tools.ToolResult{}, err
	}
	p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
	if p.Database == "" {
		return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
	}
	req, describeErr := describeExpand(p)
	if err := authorize(ctx, req, describeErr); err != nil {
		return tools.ToolResult{}, err
	}
	if service == nil {
		return tools.ToolResult{}, graphContextUnavailable()
	}
	reply, callErr := service.ExpandGraph(ctx, p.query())
	if callErr != nil {
		return tools.ToolResult{}, serviceError(callErr)
	}
	return boundedJSON(expandResult{Expansion: reply,
		Provenance: contextProvenanceOf(reply.Generation, reply.ObservedAt), UntrustedData: true})
}

func contextProvenanceOf(generation seam.PalaceGraphGeneration, observedAt string) contextProvenance {
	return contextProvenance{Database: generation.Database, Sequence: generation.Sequence,
		Digest: generation.Digest, GraphRevision: generation.GraphRevision, ObservedAt: observedAt}
}

// graphContextUnavailable names which authority is missing, so an operator reading
// the refusal knows the family mounted and one authority did not, rather than
// suspecting the whole tool.
func graphContextUnavailable() error {
	return &Error{Code: seam.CodeRouteUnavailable,
		Message: "Palace graph context and expansion are unavailable on this host; query, link and unlink are not affected"}
}
