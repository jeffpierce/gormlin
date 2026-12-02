package palace

// graph_context_wire.go — the seam.PalaceGraphContextService adapter: request
// validation, defaults and the internal/seam wire shaping for the two read-only
// actions palace_graph carries, `context` and `expand`.
//
// Gormlin-native; nothing ported. The earlier implementation had no wire boundary for either
// action. Split from graph_context_service.go and graph_expand_service.go at the
// service boundary for the 300-line file limit; those files carry the Palace
// side and this one carries only the crossing.
//
// internal/seam/palace_graph_context.go is the canonical wire
// and states the field
// rules; this file is what fills those fields, and three of them are decided here:
//
//   - NodeCap is reported, not inferred. BuildGraphContext's cap is
//     maxGraphNodes + len(seedIDs) over the REQUESTED seeds — "30 plus seeds",
//     the earlier implementation's exact number — so the same expression
//     produces the reported value and no consumer re-derives it from a constant
//     it cannot see.
//   - Nodes are rendered in ascending memory ID. The stage also orders each
//     frontier and its candidates before applying the cap; sorting a completed
//     map at this wire boundary alone would not fix selection.
//   - OmittedNodesLowerBound is true for every depth other than 1, because a
//     node the cap omitted short of the last level is not expanded, so its own
//     neighbours further out are not counted. OmittedNodes is nonzero exactly
//     when Truncated is true; Truncated remains the answer to whether the
//     result was complete.

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.PalaceGraphContextService = (*GraphContextService)(nil)

const (
	graphContextModeSummary = "summary"
	graphContextModeFull    = "full"
	graphContextMaxSeeds    = 64
)

// GraphContextNodeCap is the effective node cap for a context call with the given
// number of requested seeds: 30 plus seeds, the one number every consumer cites.
func GraphContextNodeCap(seeds int) int { return maxGraphNodes + seeds }

// GraphContext validates a context request, runs the stage and shapes the reply.
func (svc *GraphContextService) GraphContext(ctx context.Context, in seam.PalaceGraphContextQuery) (seam.PalaceGraphContextReply, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceGraphContextReply{}, err
	}
	if err := graphContextValidateTarget(in.Database, in.SeedIDs); err != nil {
		return seam.PalaceGraphContextReply{}, err
	}
	depth := in.Depth
	if depth == 0 {
		depth = 1
	}
	if depth < 1 || depth > 2 {
		return seam.PalaceGraphContextReply{}, graphExpandRefused(
			"The Palace graph context depth must be 1 or 2.", "graph_context_depth_invalid")
	}
	mode := in.Mode
	if mode == "" {
		mode = graphContextModeSummary
	}
	if mode != graphContextModeSummary && mode != graphContextModeFull {
		return seam.PalaceGraphContextReply{}, graphExpandRefused(
			"The Palace graph context mode must be summary or full.", "graph_context_mode_invalid")
	}

	_, activeOnly, err := graphReadIntent(in.Intent)
	if err != nil {
		return seam.PalaceGraphContextReply{}, err
	}
	result, err := svc.Context(ctx, in.Database, in.SeedIDs, depth, mode, activeOnly)
	if err != nil {
		return seam.PalaceGraphContextReply{}, err
	}
	built := result.Context
	reply := seam.PalaceGraphContextReply{
		Database: result.Database,
		Generation: seam.PalaceGraphGeneration{Database: result.Database, Sequence: result.GenerationSeq,
			Digest: result.GenerationDigest, GraphRevision: result.GenerationGraphRv},
		Mode: mode, Depth: depth, SeedIDs: append([]int64(nil), built.SeedIDs...),
		NodeCap: GraphContextNodeCap(len(in.SeedIDs)),
		Nodes:   graphContextNodesWire(result.Database, built.Nodes, built.Archived),
		Edges:   graphContextEdgesWire(built.Edges),
		// Truncated and OmittedNodes come straight from the stage; only the
		// lower-bound label is added, and only where the stage documents one.
		TotalEdges: built.TotalEdges, Truncated: built.Truncated,
		OmittedNodes: built.OmittedNodes, OmittedNodesLowerBound: depth != 1,
		ObservedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		EdgeClassCounts: built.ClassCounts, SimilarityState: built.SimilarityState,
		SimilarityPendingSeeds: built.PendingSeeds, SimilarityBuild: built.SimilarityBuild, SkippedArchived: built.SkippedArchived}
	return reply, nil
}

// graphContextNodesWire renders the stage's node map in ascending memory id, each
// node carrying the canonical `<database>/memory/<decimal id>` identity
// beside its bounded summary.
//
// This sort is the belt-and-braces, not the only one: the stage
// itself now renders in ascending id and publishes that order as
// GraphContext.NodeOrder (graph_context.go). Sorting the map keys again here is
// independent of the stage's own ordering, so the wire order is correct even if a
// future stage edit loses it — which is exactly why both are kept.
func graphContextNodesWire(database string, nodes map[int64]string, archived map[int64]bool) []seam.PalaceGraphContextNode {
	ids := make([]int64, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]seam.PalaceGraphContextNode, 0, len(ids))
	for _, id := range ids {
		out = append(out, seam.PalaceGraphContextNode{MemoryID: id,
			Node: crosslinkNodeIdentity(database, id), Summary: nodes[id], IsArchived: archived[id]})
	}
	return out
}

// graphContextEdgesWire renders the counted semantic rows. The slice is empty in
// summary mode, where the stage counts edges without collecting them; TotalEdges
// still reports the exact count, so an empty Edges list is never a claim that
// there were none.
func graphContextEdgesWire(edges []GraphEdge) []seam.PalaceGraphContextEdge {
	out := make([]seam.PalaceGraphContextEdge, 0, len(edges))
	for _, edge := range edges {
		out = append(out, seam.PalaceGraphContextEdge{Source: edge.Source, Target: edge.Target,
			RelationType: edge.Type, Strength: edge.Strength, Class: edge.Class.String(), Derived: edge.Derived})
	}
	return out
}

// ExpandGraph validates an expansion request, runs the walk and shapes the reply.
// Both caps are REQUIRED: the contract calls them explicit, a zero cap is a
// meaningful instruction ("take nothing"), and defaulting an absent one would put
// a number the caller never chose into a bounded walk.
func (svc *GraphContextService) ExpandGraph(ctx context.Context, in seam.PalaceGraphExpandQuery) (seam.PalaceGraphExpandReply, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceGraphExpandReply{}, err
	}
	if err := graphContextValidateTarget(in.Database, in.SeedIDs); err != nil {
		return seam.PalaceGraphExpandReply{}, err
	}
	if in.FanoutCap == nil || in.VisitedNodeCap == nil {
		return seam.PalaceGraphExpandReply{}, graphExpandRefused(
			"A Palace graph expansion must state fanout_cap and visited_node_cap.", "graph_expand_cap_required")
	}
	if *in.FanoutCap < 0 || *in.VisitedNodeCap < 0 {
		return seam.PalaceGraphExpandReply{}, graphExpandRefused(
			"A Palace graph expansion cap must not be negative.", "graph_expand_cap_negative")
	}
	// An unrecognized intent is NOT normalized: it is retained and fails closed
	// with a zero hop budget, which the reply reports together with the policy's
	// own reason for every relation.
	intent := AuthorityIntent(in.Intent)
	if in.Intent == "" {
		intent = DefaultAuthorityIntent
	}

	result, err := svc.Expand(ctx, in.Database, in.SeedIDs, intent, *in.FanoutCap, *in.VisitedNodeCap)
	if err != nil {
		return seam.PalaceGraphExpandReply{}, err
	}
	return seam.PalaceGraphExpandReply{
		Database: result.Database,
		Generation: seam.PalaceGraphGeneration{Database: result.Database, Sequence: result.GenerationSeq,
			Digest: result.GenerationDigest, GraphRevision: result.GenerationGraphRv},
		Intent: string(result.Policy.Intent()), HopBudget: result.Policy.HopBudget(),
		FanoutCap: *in.FanoutCap, VisitedNodeCap: *in.VisitedNodeCap,
		SeedIDs:      append([]int64(nil), in.SeedIDs...),
		Paths:        graphExpandPathsWire(result),
		CapHits:      graphExpandCapHitsWire(result.Walk.CapHits),
		Decisions:    graphExpandDecisionsWire(result.Decisions),
		VisitedNodes: result.Walk.VisitedNodes, LiftRefused: result.LiftRefused,
		ObservedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		EdgeClassCounts: result.ClassCounts, SimilarityState: result.SimilarityState,
		SimilarityBuild: result.SimilarityBuild, SkippedArchived: result.SkippedArchived}, nil
}

// graphExpandPathsWire renders each walked path with its receipt verdict. A path
// whose receipt refused carries ReceiptComplete false and the refusal's cause,
// rather than being dropped or presented as admitted.
func graphExpandPathsWire(result GraphExpandResult) []seam.PalaceGraphExpandPath {
	out := make([]seam.PalaceGraphExpandPath, 0, len(result.Walk.Nodes))
	for _, path := range result.Walk.Nodes {
		node := path.Node.String()
		wire := seam.PalaceGraphExpandPath{Seed: path.Seed.String(), Node: node,
			Hops: graphExpandHopsWire(path.Path)}
		if receipt, ok := result.Receipts[node]; ok {
			wire.Decision, wire.Reason = receipt.Decision, receipt.Reason
			wire.AdmissionBasis = string(receipt.Admission.Basis)
			wire.AdmissionRule = receipt.Admission.Rule
			wire.Evidence = append([]string(nil), receipt.Admission.Evidence...)
			wire.ReceiptComplete = true
		} else {
			wire.ReceiptCause = result.ReceiptCauses[node]
		}
		out = append(out, wire)
	}
	return out
}

func graphExpandHopsWire(hops []GraphExpansionHop) []seam.PalaceGraphExpandHop {
	out := make([]seam.PalaceGraphExpandHop, 0, len(hops))
	for _, hop := range hops {
		out = append(out, seam.PalaceGraphExpandHop{
			From: hop.From.String(), To: hop.To.String(),
			Source: hop.Edge.From.String(), Target: hop.Edge.To.String(),
			RelationType: hop.RelationType, Direction: string(hop.Direction),
			Class: int(hop.Edge.Class), ClassName: graphClassName(hop.Edge.Class),
			Confidence: hop.Edge.Confidence,
			ValidFrom:  hop.Edge.ValidFrom.UTC().Format(time.RFC3339Nano),
		})
	}
	return out
}

func graphExpandCapHitsWire(hits []GraphExpansionCapHit) []seam.PalaceGraphExpandCapHit {
	out := make([]seam.PalaceGraphExpandCapHit, 0, len(hits))
	for _, hit := range hits {
		out = append(out, seam.PalaceGraphExpandCapHit{Kind: hit.Kind, At: hit.At.String(),
			Depth: hit.Depth, Candidates: hit.Candidates, Taken: hit.Taken})
	}
	return out
}

func graphExpandDecisionsWire(decisions []GraphExpansionDecision) []seam.PalaceGraphExpandDecision {
	out := make([]seam.PalaceGraphExpandDecision, 0, len(decisions))
	for _, decision := range decisions {
		out = append(out, seam.PalaceGraphExpandDecision{
			RelationType: decision.RelationType, Direction: string(decision.Direction),
			Intent: string(decision.Intent), Classification: string(decision.Classification),
			Walkable: decision.Walkable, HopBudget: decision.HopBudget,
			ReasonCode: decision.ReasonCode, Reason: decision.Reason})
	}
	return out
}

// graphContextValidateTarget refuses a blank or malformed database name, an empty
// seed list and a non-positive seed id. Seeds are bounded so a request cannot ask
// for an unbounded number of BFS roots.
func graphContextValidateTarget(database string, seedIDs []int64) error {
	if !crosslinkQueryNameOK(database) {
		return graphExpandRefused("The Palace graph request names an invalid database.", "graph_database_invalid")
	}
	if len(seedIDs) == 0 {
		return graphExpandRefused("A Palace graph request must name at least one seed memory.", "graph_seeds_empty")
	}
	if len(seedIDs) > graphContextMaxSeeds {
		return graphExpandRefused("A Palace graph request names too many seed memories.", "graph_seeds_bound_exceeded")
	}
	seen := make(map[int64]struct{}, len(seedIDs))
	for _, id := range seedIDs {
		if id < 1 {
			return graphExpandRefused("A Palace graph seed memory id must be positive.", "graph_seed_invalid")
		}
		if _, duplicate := seen[id]; duplicate {
			return graphExpandRefused("A Palace graph request names one seed memory twice.", "graph_seed_duplicate")
		}
		seen[id] = struct{}{}
	}
	return nil
}

// graphExpandRefused is ERR-PROTOCOL-UNQUALIFIED for these two actions, with the
// exact cause in the log rather than prose.
func graphExpandRefused(message, cause string) error {
	return graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, cause)
}
