package palacegraph

// family_context.go — the `context` and `expand` action arms of palace_graph.
// Same header as family.go; split at a function boundary for the 300-line file
// limit.
//
// Gormlin-native; nothing ported. The earlier implementation exposed neither action as a tool.
//
// The reply's completeness answers are passed through verbatim. Its generation
// provenance is logged at this boundary so it does not add a second agent-facing
// provenance block beside the useful graph result.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type contextResult struct {
	Context seam.PalaceGraphContextReply `json:"context"`
}

type expandResult struct {
	Expansion seam.PalaceGraphExpandReply `json:"expansion"`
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
		return tools.ToolResult{}, invalid("database is required when neither a captured personal database nor a configured global default is available")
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
	slog.InfoContext(ctx, "palace graph context observed", "module", FamilyName, "action", "context", "receipt", true,
		"operation_id", tools.ExecutionContextFrom(ctx).OperationID, "database", reply.Generation.Database,
		"sequence", reply.Generation.Sequence, "digest", reply.Generation.Digest,
		"graph_revision", reply.Generation.GraphRevision, "observed_at", reply.ObservedAt)
	return boundedJSON(contextResult{Context: reply})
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
		return tools.ToolResult{}, invalid("database is required when neither a captured personal database nor a configured global default is available")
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
	slog.InfoContext(ctx, "palace graph expansion observed", "module", FamilyName, "action", "expand", "receipt", true,
		"operation_id", tools.ExecutionContextFrom(ctx).OperationID, "database", reply.Generation.Database,
		"sequence", reply.Generation.Sequence, "digest", reply.Generation.Digest,
		"graph_revision", reply.Generation.GraphRevision, "observed_at", reply.ObservedAt)
	return boundedJSON(expandResult{Expansion: reply})
}

// graphContextUnavailable names which authority is missing, so an operator reading
// the refusal knows the family mounted and one authority did not, rather than
// suspecting the whole tool.
func graphContextUnavailable() error {
	return &Error{Code: seam.CodeRouteUnavailable,
		Message: "Palace graph context and expansion are unavailable on this host; query, link and unlink are not affected"}
}
