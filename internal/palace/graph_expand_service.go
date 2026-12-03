package palace

// graph_expand_service.go — the Palace-side surface for the `expand` read
// action palace_graph carries: lift a View's semantic
// rows, run the bounded walk under an explicit policy, and attach a complete
// path receipt to every admitted neighbor.
//
// Gormlin-native; nothing ported. Reference only: the earlier code ran this walk
// inside its recall engine (graph_stage.go) against a locked *Engine and never
// exposed it as its own read surface, so there is nothing to port. The stages
// this file drives ARE ports and carry their own headers:
// graph_expansion_policy.go (admission), graph_path_walk.go (the walk),
// graph_path_receipts.go (the receipt, owned by authority-maintenance
// and imported here), and graph_typed_edge_lift.go (the type seam).
//
// It is a companion to graph_context_service.go under the same rules (expansion policy, walk and path receipts): acquire a
// View, compute with no lock held, copy what is returned, Release, retain
// nothing.
//
// Two decisions are recorded here because a reader would otherwise have to infer
// them:
//
//   - The walk reads EDGE ROWS ONLY, so the crosslink rules let it treat an
//     unchanged GraphRevision as fresh across a Digest change. This service still
//     acquires the current View per call — it retains no derived state, so there
//     is nothing for that allowance to save — and reports the GraphRevision it
//     ran at so a consumer that caches may apply the allowance itself.
//   - The receipt's admission vocabulary has exactly two bases
//     (graph_path_receipts.go). A walk admission is the relation-policy decision,
//     not independent soft evidence from a query, so it is recorded as
//     GraphPathAdmissionHardLifecycle with the policy's reason code as the rule
//     and the per-hop `relation:direction` decisions as its evidence. The soft
//     gate's basis belongs to the recall stage that owns a soft decision, and
//     claiming it here would assert evidence this stage never read.

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GraphExpandResult is the detached output of one expansion, with the seam-safe
// provenance triple beside it. No View, Generation or borrowed slice escapes.
type GraphExpandResult struct {
	Walk      GraphExpansionWalk
	Policy    GraphExpansionPolicy
	Decisions []GraphExpansionDecision
	Receipts  map[string]GraphPathReceipt
	// ReceiptCauses names, per walked node, why a receipt could not be built.
	// A path with an entry here is reported with its cause instead of being
	// presented as admitted: "A receipt that cannot account for the chain
	// refuses, at construction and at both wire boundaries."
	ReceiptCauses map[string]string
	// LiftRefused counts stored semantic rows the type seam refused to lift.
	// They are reported, never silently dropped.
	LiftRefused int
	// ClassCounts counts the edges offered to the walk per class name;
	// SimilarityState is "ready" or why derived similar edges were absent.
	ClassCounts       map[string]int
	SimilarityState   string
	SimilarityBuild   *seam.PalaceSimilarityDegradation
	SkippedArchived   int
	SeedNodes         []NodeRef
	Database          string
	GenerationDigest  string
	GenerationSeq     uint64
	GenerationGraphRv uint64
}

// Expand acquires database's current View, lifts its semantic rows, walks them
// under an explicit intent and explicit non-negative caps, builds one receipt per
// admitted neighbor, releases the View and returns a detached result.
//
// fanoutCap and visitedNodeCap are the caller's explicit numbers: a zero cap is
// valid and takes nothing, and a negative cap is an error from the walk itself
// rather than a value this function normalizes away.
func (svc *GraphContextService) Expand(ctx context.Context, database string, seedIDs []int64,
	intent AuthorityIntent, fanoutCap, visitedNodeCap int,
) (GraphExpandResult, error) {
	started := time.Now()
	view, err := svc.source.AcquireView(ctx, database)
	if err != nil {
		svc.expandDiagnostic(database, Generation{}, started, "unavailable", CauseProjectionUnavailable, intent, 0, 0)
		return GraphExpandResult{}, err
	}
	defer view.Release()

	policy := NewGraphExpansionPolicy(intent)
	edges, refused, err := liftViewSemanticEdges(ctx, view, database)
	if err != nil {
		svc.expandDiagnostic(database, view.Generation(), started, "cancelled", "context_cancelled", intent, 0, 0)
		return GraphExpandResult{}, err
	}
	// Under current intent an archived memory is never walked to or through and
	// spends no cap (Jeff 2026-12-01 14:00 PT, "Hide on current"); historical
	// keeps every row.
	edges, skippedArchived := recallScopedClaims(view, database, edges, intent == AuthorityIntentCurrent)
	derived := similarityDerivedFor(ctx, svc.source, view)
	edges = append(edges, derived.claims(database)...)
	classCounts := graphClaimClassCounts(edges)
	seeds, err := expandSeedNodes(view, database, seedIDs)
	if err != nil {
		svc.expandDiagnostic(database, view.Generation(), started, "refused", "seed_unliftable", intent, 0, 0)
		return GraphExpandResult{}, graphExpandRefused(err.Error(), "seed_unliftable")
	}

	walk, err := WalkGraphExpansion(seeds, edges, policy, fanoutCap, visitedNodeCap)
	if err != nil {
		svc.expandDiagnostic(database, view.Generation(), started, "refused", "walk_bound_invalid", intent, 0, 0)
		return GraphExpandResult{}, graphExpandRefused(err.Error(), "walk_bound_invalid")
	}

	receipts, causes := expandPathReceipts(walk, policy)
	generation := view.Generation()
	svc.expandDiagnostic(database, generation, started, "success", "graph_expand_walked", intent,
		len(walk.Nodes), len(walk.CapHits), "visited_nodes", walk.VisitedNodes,
		"hop_budget", policy.HopBudget(), "fanout_cap", fanoutCap, "visited_node_cap", visitedNodeCap,
		"lift_refused", refused, "receipts", len(receipts), "receipts_refused", len(causes),
		"edge_class_counts", classCounts, "similarity_state", derived.state, "skipped_archived", skippedArchived)

	return GraphExpandResult{
		Walk: walk, Policy: policy, Decisions: policy.Decisions(),
		Receipts: receipts, ReceiptCauses: causes, LiftRefused: refused, SeedNodes: seeds,
		ClassCounts: classCounts, SimilarityState: derived.state, SimilarityBuild: derived.build, SkippedArchived: skippedArchived,
		Database: database, GenerationDigest: generation.Digest,
		GenerationSeq: generation.Sequence, GenerationGraphRv: generation.GraphRevision,
	}, nil
}

// liftViewSemanticEdges walks the View's outgoing edge index once — EachEdge
// yields each logical row exactly once in deterministic order — and lifts every
// stored row of every class through the one type seam (Jeff 2026-12-01: "no
// edges means no graph"; the semantic-only filter is gone). The walk policy
// decides per row; a row the lift refuses is counted, never dropped in silence.
func liftViewSemanticEdges(ctx context.Context, view View, database string) ([]ClassedSemanticEdge, int, error) {
	lifted := make([]ClassedSemanticEdge, 0, view.EdgeCount())
	refused := 0
	err := view.EachEdge(ctx, func(edge Edge) bool {
		row, liftErr := LiftStoredEdge(database, edge)
		if liftErr != nil {
			refused++
			return true
		}
		lifted = append(lifted, row.ClassedSemanticEdge)
		return true
	})
	if err != nil {
		return nil, 0, err
	}
	return lifted, refused, nil
}

// expandSeedNodes turns the requested memory ids into seed NodeRefs, keeping the
// caller's order so the walk's own sort is the only ordering. A seed that is not
// in the snapshot is skipped — it has no neighborhood to expand — while a seed
// whose identity cannot be formed is an error, because that is a malformed
// request rather than an absent memory.
func expandSeedNodes(view View, database string, seedIDs []int64) ([]NodeRef, error) {
	seeds := make([]NodeRef, 0, len(seedIDs))
	for _, id := range seedIDs {
		if _, present := view.Memory(id); !present {
			continue
		}
		ref, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(id, 10))
		if err != nil {
			return nil, fmt.Errorf("palace: expand seed %d: %w", id, err)
		}
		seeds = append(seeds, ref)
	}
	return seeds, nil
}

// expandPathReceipts builds one receipt per walked path. A receipt that cannot
// account for the chain from seed to subject refuses, and its cause is recorded
// against that node instead of the path being presented as admitted.
func expandPathReceipts(walk GraphExpansionWalk, policy GraphExpansionPolicy) (map[string]GraphPathReceipt, map[string]string) {
	receipts := make(map[string]GraphPathReceipt, len(walk.Nodes))
	causes := make(map[string]string)
	for _, path := range walk.Nodes {
		admission, reason := expandPathAdmission(path, policy)
		receipt, err := NewGraphPathReceiptFromWalk(path, expandDecisionAdmitted, reason, admission)
		if err != nil {
			causes[path.Node.String()] = err.Error()
			continue
		}
		receipts[path.Node.String()] = receipt
	}
	return receipts, causes
}

// expandDecisionAdmitted is the receipt decision for a neighbor the walk
// admitted. A rejected neighbor has no admitted path and never reaches here.
const expandDecisionAdmitted = "admitted"

// expandPathAdmission records the policy decision that admitted the final hop as
// the receipt's admission, with every hop's relation and direction as evidence,
// so an audit can re-derive the whole chain's admission from the receipt alone.
func expandPathAdmission(path GraphExpansionPath, policy GraphExpansionPolicy) (GraphPathAdmission, string) {
	evidence := make([]string, 0, len(path.Path))
	rule, reason := "", ""
	for _, hop := range path.Path {
		decision := graphHopDecision(policy, hop)
		evidence = append(evidence, fmt.Sprintf("%s:%s:%s", hop.RelationType, hop.Direction, decision.ReasonCode))
		rule, reason = decision.ReasonCode, decision.Reason
	}
	if rule == "" {
		// A zero-hop path cannot exist in the walk's output (a path is created
		// only when a hop is taken), and the receipt stage refuses one anyway.
		// Naming the state is better than emitting a blank rule the receipt
		// validator would reject with a less specific message.
		rule, reason = "no_hop_admitted", "the walked path carries no hop to explain"
	}
	return GraphPathAdmission{Basis: GraphPathAdmissionHardLifecycle, Rule: rule, Evidence: evidence}, reason
}

// expandDiagnostic logs under the registered module palace.crosslink, operation
// graph_expand, per this contract's Failure, bounds, diagnostics section. No
// memory subject, content, keyword, vector or credential material appears, and
// node and memory ids stay out of the label set.
func (svc *GraphContextService) expandDiagnostic(database string, generation Generation, started time.Time,
	outcome, cause string, intent AuthorityIntent, admitted, capHits int, extra ...any,
) {
	if svc == nil || svc.log == nil {
		return
	}
	args := []any{
		"module", "palace.crosslink", "operation", "graph_expand",
		"database", database,
		"generation_sequence", generation.Sequence, "generation_digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision,
		"intent", string(intent), "admitted", admitted, "cap_hits", capHits,
		"duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause,
	}
	args = append(args, extra...)
	logOutcome(svc.log, outcome, "palace graph expand", args...)
}
