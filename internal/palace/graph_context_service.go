// Gormlin-native; nothing ported. Reference only: the earlier implementation has no
// service-layer equivalent — BuildGraphContext was called directly on a
// locked *Engine. This file is the seam-facing surface the crosslink
// section needs: acquire a View, compute unlocked, copy the
// result, Release. internal/seam/palace_graph_context.go (the bridge wire
// types and the palace_graph tool's context/expand actions) and
// its registration into the tool dispatcher are requested from the
// tool-face/bridge owner rather than built here.
package palace

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// GraphContextService is the crosslink owner's Palace-side surface for graph
// context, independent of any bridge or tool wiring. It depends only on the
// seam's ProjectionSource, never on *Store directly, so a caller cannot hold
// a View or a Generation past this call — the rule that non-Palace
// modules never read Palace snapshots or in-memory structures.
type GraphContextService struct {
	source ProjectionSource
	log    *slog.Logger
	// expandSlots holds, per database, the expand index of its newest saved
	// state (graph_expand_index.go).
	expandSlots sync.Map
}

// NewGraphContextService constructs a service over source. A nil logger
// disables diagnostics rather than panicking.
func NewGraphContextService(source ProjectionSource, log *slog.Logger) *GraphContextService {
	return &GraphContextService{source: source, log: log}
}

// GraphContextResult pairs a built GraphContext with the internal/seam
// provenance form the seam requires for anything that crosses out of
// internal/palace — {database, digest, sequence}, never a View or a
// Generation.
type GraphContextResult struct {
	Context           *GraphContext
	Database          string
	GenerationDigest  string
	GenerationSeq     uint64
	GenerationGraphRv uint64
}

// Context acquires database's current View, computes a GraphContext over it,
// releases the View before returning, and reports the seam-safe provenance
// triple alongside the result. It keys freshness on Digest — the stage reads
// memory subject, content and the foundational flag — and never bumps access
// tracking.
func (svc *GraphContextService) Context(ctx context.Context, database string, seedIDs []int64, depth int, mode string, activeOnly bool) (GraphContextResult, error) {
	started := time.Now()
	view, err := svc.source.AcquireView(ctx, database)
	if err != nil {
		svc.diagnostic(database, Generation{}, started, "unavailable", "projection_unavailable", depth, mode)
		return GraphContextResult{}, err
	}
	defer view.Release()

	derived := similarityDerivedFor(ctx, svc.source, view)
	built, err := BuildGraphContextScoped(ctx, view, seedIDs, depth, mode, derived, activeOnly)
	if err != nil {
		svc.diagnostic(database, view.Generation(), started, "cancelled", "context_cancelled", depth, mode)
		return GraphContextResult{}, err
	}

	generation := view.Generation()
	svc.diagnostic(database, generation, started, "success", "graph_context_built", depth, mode,
		"node_count", len(built.Nodes), "total_edges", built.TotalEdges,
		"truncated", built.Truncated, "omitted_nodes", built.OmittedNodes,
		"edge_class_counts", built.ClassCounts, "derived_edges", built.DerivedEdges, "similarity_state", built.SimilarityState,
		"similarity_pending_seeds", built.PendingSeeds, "active_only", activeOnly, "skipped_archived", built.SkippedArchived)

	return GraphContextResult{
		Context:           built,
		Database:          database,
		GenerationDigest:  generation.Digest,
		GenerationSeq:     generation.Sequence,
		GenerationGraphRv: generation.GraphRevision,
	}, nil
}

// diagnostic logs under the registered module palace.crosslink, operation
// graph_context, per this contract's Failure, bounds, diagnostics section.
// No memory subject, content, keyword, vector or credential material ever
// appears; memory and node IDs stay out of the label set.
func (svc *GraphContextService) diagnostic(database string, generation Generation, started time.Time, outcome, cause string, depth int, mode string, extra ...any) {
	if svc == nil || svc.log == nil {
		return
	}
	args := []any{
		"module", "palace.crosslink", "operation", "graph_context",
		"database", database,
		"generation_sequence", generation.Sequence, "generation_digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision,
		"depth", depth, "mode", mode,
		"duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause,
	}
	args = append(args, extra...)
	logOutcome(svc.log, outcome, "palace graph context", args...)
}
