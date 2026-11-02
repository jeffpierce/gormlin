package bridge

// route_palace_graph_context.go — the transport edge for the two graph verbs
// contracts/catalog/palace-crosslink.v1.md "Query, follow and face" names beside
// the crosslink ones: gormlin.palace.graph.context.v1 and
// gormlin.palace.graph.expand.v1. Same pattern and same header rules as
// route_palace_crosslink.go, split at the schema-family boundary for CLAUDE.md's
// 300-line bound.
//
// W-native; no quarry provenance. Reference only: the quarry ran BuildGraphContext
// and its expansion walk inside its recall engine and exposed neither over a wire.
//
// Both are QUERIES and never commands: they acquire a View, compute with no lock
// held, copy what they return, Release, retain nothing, own no bytes and never bump
// access tracking. The allowlist below is what enforces that, before any route sees
// the envelope.
//
// They share one Deps field and one service (seam.PalaceGraphContextService) but
// get their own route functions, because their budgets and their diagnostics differ
// and because "context is unavailable" and "expansion is unavailable" are the same
// fact here — one authority — while a shared handler that switched on the schema
// would hide which of the two the operator actually called.
//
// This edge validates SHAPE only (request bound, unknown fields, trailing JSON).
// Depth, mode, intent, the seed set and the two REQUIRED caps have exactly one
// authority, internal/palace/graph_context_wire.go, and its typed cause is what
// reaches the page. In particular the caps are pointers all the way through: a
// zero cap is a valid instruction ("take nothing") and an absent cap is a refusal,
// so this boundary must not default one into existence.

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceGraphContext = "gormlin.palace.graph.context.v1"
	SchemaPalaceGraphExpand  = "gormlin.palace.graph.expand.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPalaceGraphContext] = struct{}{}
	schemaTable[KindReply][SchemaPalaceGraphContext] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceGraphExpand] = struct{}{}
	schemaTable[KindReply][SchemaPalaceGraphExpand] = struct{}{}
}

// routePalaceGraphContext answers the bounded-neighborhood read. A nil service
// refuses capability-not-wired and never an empty neighborhood: "this host cannot
// read graph context" and "this memory has no neighbors" are opposite facts.
func (r *Router) routePalaceGraphContext(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceGraphContext == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank graph context is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var query seam.PalaceGraphContextQuery
		if err := decodePalaceCrosslinkWire(env.Payload, &query, "graph context"); err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		reply, err := deps.PalaceGraphContext.GraphContext(ctx, query)
		if err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		// node_cap, truncated and the lower-bound label are the contract's exact
		// completeness answers; they are logged as the reply states them, never
		// recomputed from a constant this file cannot see.
		log.Info("bridge: Palace graph context completed", "schema", env.SchemaVersion,
			"database", reply.Database, "seeds", len(reply.SeedIDs), "depth", reply.Depth,
			"mode", reply.Mode, "node_cap", reply.NodeCap, "nodes", len(reply.Nodes),
			"total_edges", reply.TotalEdges, "truncated", reply.Truncated,
			"omitted_nodes", reply.OmittedNodes,
			"omitted_nodes_lower_bound", reply.OmittedNodesLowerBound,
			"generation_sequence", reply.Generation.Sequence,
			"graph_revision", reply.Generation.GraphRevision)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// routePalaceGraphExpand answers the bounded walk with its path receipts. It
// carries a longer budget than context because the walk lifts every semantic row
// before policy runs, and a hung read must surface as a timeout rather than hold a
// diagnostic lane slot.
func (r *Router) routePalaceGraphExpand(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceGraphContext == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank graph expansion is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		var query seam.PalaceGraphExpandQuery
		if err := decodePalaceCrosslinkWire(env.Payload, &query, "graph expansion"); err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		reply, err := deps.PalaceGraphContext.ExpandGraph(ctx, query)
		if err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		// Rejections are as loggable as traversals: decisions counts every
		// relation/direction the policy ruled on, cap_hits every bound the walk met,
		// and lift_refused the stored rows the type seam would not lift.
		log.Info("bridge: Palace graph expansion completed", "schema", env.SchemaVersion,
			"database", reply.Database, "seeds", len(reply.SeedIDs), "intent", reply.Intent,
			"hop_budget", reply.HopBudget, "fanout_cap", reply.FanoutCap,
			"visited_node_cap", reply.VisitedNodeCap, "visited_nodes", reply.VisitedNodes,
			"paths", len(reply.Paths), "cap_hits", len(reply.CapHits),
			"decisions", len(reply.Decisions), "lift_refused", reply.LiftRefused,
			"generation_sequence", reply.Generation.Sequence,
			"graph_revision", reply.Generation.GraphRevision)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
