package palace

// authority_stage_value_test.go — Gormlin-native. This is the test authority_stage.go's
// header names in place of the earlier authority_stage_test.go and
// authority_supersession_contracts_test.go, both of which assert through a locked
// earlier *Engine and e.applyAuthorityStage and cannot compile against the seam.
// Every rule they asserted is asserted here at value level against
// ApplyRecallAuthority: no reorder, no score change, collapse with its receipt,
// heads on a superseded result, amendments and conflicts as bundles never appended
// to the set, and the best-effort uncollapsed answer with its warning.

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const authorityStageTestDB = "stage"

func authorityStageNode(id int64) NodeRef { return authorityNodeForMemory(authorityStageTestDB, id) }

// authorityStageWireNode is the node as a bundle consumer reads it.
func authorityStageWireNode(id int64) seam.PalaceAuthorityNode {
	node := authorityStageNode(id)
	return seam.PalaceAuthorityNode{Namespace: node.Namespace, Kind: node.Kind, StableID: node.StableID}
}

func authorityStageClaim(from, to int64, relation string) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From: authorityStageNode(from), To: authorityStageNode(to), RelationType: relation,
			Provenance: Provenance{Source: ProvenanceSourceMigration, Actor: "fixture",
				CreatedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)},
			Confidence: 1, ValidFrom: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		},
		Class: EdgeClassSemantic,
	}
}

func authorityStageInput(claims []ClassedSemanticEdge, ids ...int64) RecallAuthorityInput {
	results := make([]FusedCandidate, 0, len(ids))
	pool := make(map[int64]Memory, len(ids))
	for rank, id := range ids {
		results = append(results, FusedCandidate{ID: id, Rank: rank + 1, FusionScore: 1 / float64(rank+1)})
		pool[id] = Memory{ID: id, Subject: "fixture"}
	}
	return RecallAuthorityInput{Database: authorityStageTestDB, Intent: AuthorityIntentCurrent,
		Claims: claims, Results: results, Pool: pool}
}

// authorityStageBundle decodes a bundle as seam.PalaceResultAuthority, the one wire shape consumers read.
func authorityStageBundle(t *testing.T, out RecallAuthorityOutput, id int64) seam.PalaceResultAuthority {
	t.Helper()
	raw, ok := out.Bundles[id]
	if !ok {
		t.Fatalf("no authority bundle for memory %d", id)
	}
	var authority seam.PalaceResultAuthority
	if err := json.Unmarshal(raw, &authority); err != nil {
		t.Fatalf("decode bundle for %d: %v", id, err)
	}
	return authority
}

func authorityStageProjection() *AuthorityProjection {
	return NewAuthorityProjection(nil, slog.New(slog.DiscardHandler))
}

// With no authored claims the gated set must come out byte-identical and the stage
// must say nothing at all: "the stage ran and found nothing" is not the same fact as
// "there was nothing for the stage to read".
func TestApplyRecallAuthorityWithoutClaimsReturnsInputUnchanged(t *testing.T) {
	in := authorityStageInput(nil, 7, 8, 9)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if len(out.Results) != 3 || out.Results[0].ID != 7 || out.Results[2].ID != 9 {
		t.Fatalf("results = %+v, want the input order unchanged", out.Results)
	}
	if len(out.Bundles) != 0 || out.Receipts != 0 || out.Warning != "" {
		t.Fatalf("stage spoke with no claims to read: %+v", out)
	}
}

// Collapse is the only permitted shape change besides exclusion: the duplicate is
// presented once under its canonical node, the survivor carries the collapse
// receipt naming the absorbed id, and no score or rank moves.
func TestApplyRecallAuthorityCollapsesDuplicateAndKeepsOrderAndScores(t *testing.T) {
	claims := []ClassedSemanticEdge{authorityStageClaim(2, 1, RelationDuplicateOf)}
	in := authorityStageInput(claims, 1, 2, 3)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if len(out.Results) != 2 || out.Results[0].ID != 1 || out.Results[1].ID != 3 {
		t.Fatalf("results = %+v, want 1 then 3 with 2 collapsed into 1", out.Results)
	}
	if out.Results[0].FusionScore != in.Results[0].FusionScore || out.Results[0].Rank != in.Results[0].Rank {
		t.Fatalf("collapse changed a score or rank: %+v vs %+v", out.Results[0], in.Results[0])
	}
	if out.Collapsed != 1 {
		t.Fatalf("collapsed = %d, want 1", out.Collapsed)
	}
	authority := authorityStageBundle(t, out, 1)
	if len(authority.Receipts) == 0 || authority.Receipts[0].Action != seam.PalaceAuthorityActionDuplicateCollapse {
		t.Fatalf("survivor receipts = %+v, want a duplicate_collapse receipt first", authority.Receipts)
	}
	if len(authority.Receipts[0].Nodes) != 1 || authority.Receipts[0].Nodes[0] != authorityStageWireNode(2) {
		t.Fatalf("collapse receipt nodes = %+v, want the absorbed node 2", authority.Receipts[0].Nodes)
	}
}

// A duplicate_of fork is a graph-authoring problem, not a retrieval failure: the
// honest answer is the uncollapsed set plus a named warning, never an empty recall,
// and every node stays addressable by its own id.
func TestApplyRecallAuthorityForkReturnsUncollapsedSetWithWarning(t *testing.T) {
	claims := []ClassedSemanticEdge{
		authorityStageClaim(1, 2, RelationDuplicateOf),
		authorityStageClaim(1, 3, RelationDuplicateOf),
	}
	in := authorityStageInput(claims, 1, 2, 3)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if len(out.Results) != 3 {
		t.Fatalf("results = %+v, want the uncollapsed set of 3", out.Results)
	}
	if out.Warning != "duplicate_of_fork" {
		t.Fatalf("warning = %q, want duplicate_of_fork", out.Warning)
	}
	if out.Collapsed != 0 {
		t.Fatalf("collapsed = %d, want 0 on a fork", out.Collapsed)
	}
}

// A superseded result names its canonical heads and says so in a head_selection
// receipt whose Edges are the direct supersedes claims — and changes no score.
func TestApplyRecallAuthorityNamesHeadsForSupersededResult(t *testing.T) {
	claims := []ClassedSemanticEdge{authorityStageClaim(2, 1, RelationSupersedes)}
	in := authorityStageInput(claims, 1, 2)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if out.Heads != 1 {
		t.Fatalf("heads = %d, want exactly the superseded result to report heads", out.Heads)
	}
	authority := authorityStageBundle(t, out, 1)
	if len(authority.Heads) != 1 || authority.Heads[0] != authorityStageWireNode(2) {
		t.Fatalf("heads = %+v, want node 2", authority.Heads)
	}
	found := false
	for _, receipt := range authority.Receipts {
		if receipt.Action != seam.PalaceAuthorityActionHeadSelection {
			continue
		}
		found = true
		// The wire carries the claim's storage class as its stored number.
		if len(receipt.Edges) != 1 || receipt.Edges[0].From != authorityStageWireNode(2) || receipt.Edges[0].Class != int(EdgeClassSemantic) {
			t.Fatalf("head receipt edges = %+v, want the direct semantic supersedes claim", receipt.Edges)
		}
	}
	if !found {
		t.Fatalf("receipts = %+v, want a head_selection receipt", authority.Receipts)
	}
	if _, superseder := out.Bundles[2]; superseder {
		t.Fatal("the superseding head reported an authority bundle it has nothing to say in")
	}
}

// Amendments annotate and never remove or reorder; contradictions are surfaced as
// bundles and the counterpart is NEVER appended to the result set.
func TestApplyRecallAuthorityBundlesAmendmentsAndConflictsWithoutInjecting(t *testing.T) {
	claims := []ClassedSemanticEdge{
		authorityStageClaim(5, 1, RelationAmends),
		authorityStageClaim(1, 9, RelationContradicts),
	}
	in := authorityStageInput(claims, 1)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if len(out.Results) != 1 || out.Results[0].ID != 1 {
		t.Fatalf("results = %+v, want only the one retrieved result; nothing may be injected", out.Results)
	}
	if out.Amendments != 1 || out.Conflicts != 1 {
		t.Fatalf("counts = amendments %d conflicts %d, want 1 and 1", out.Amendments, out.Conflicts)
	}
	authority := authorityStageBundle(t, out, 1)
	if len(authority.Amendments) != 1 || authority.Amendments[0] != authorityStageWireNode(5) {
		t.Fatalf("amendments = %+v, want node 5", authority.Amendments)
	}
	if len(authority.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want one bundle", authority.Conflicts)
	}
	if authority.Conflicts[0].Receipt.Subject != nil {
		t.Fatal("a symmetric contradiction bundle named a subject, inventing a precedence")
	}
}

// A result the arms produced but the pool does not hold cannot be given a node
// identity, so the whole stage is skipped for that call rather than silently
// dropping the result out of the reconstructed set.
func TestApplyRecallAuthoritySkipsWholeStageForResultWithoutMemory(t *testing.T) {
	claims := []ClassedSemanticEdge{authorityStageClaim(2, 1, RelationDuplicateOf)}
	in := authorityStageInput(claims, 1, 2)
	delete(in.Pool, 2)
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	if len(out.Results) != 2 || len(out.Bundles) != 0 {
		t.Fatalf("out = %+v, want the input set unchanged and no bundles", out)
	}
}

// An unrecognized intent degrades to the current view and says so; it never quietly
// hands a caller the historical corpus, which is what a lineage walk would be.
func TestApplyRecallAuthorityUnknownIntentDegradesToCurrent(t *testing.T) {
	claims := []ClassedSemanticEdge{authorityStageClaim(2, 1, RelationSupersedes)}
	in := authorityStageInput(claims, 1)
	in.Intent = AuthorityIntent("sideways")
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	authority := authorityStageBundle(t, out, 1)
	if authority.Intent != seam.PalaceAuthorityIntentCurrent {
		t.Fatalf("intent = %q, want the default current view", authority.Intent)
	}
	if authority.Lineage != nil {
		t.Fatal("an unknown intent walked lineage, handing back the historical corpus")
	}
}

// The historical intent is the one path that walks lineage.
func TestApplyRecallAuthorityHistoricalIntentWalksLineage(t *testing.T) {
	claims := []ClassedSemanticEdge{authorityStageClaim(2, 1, RelationSupersedes)}
	in := authorityStageInput(claims, 1)
	in.Intent = AuthorityIntentHistorical
	out, err := authorityStageProjection().ApplyRecallAuthority(context.Background(), in)
	if err != nil {
		t.Fatalf("ApplyRecallAuthority: %v", err)
	}
	authority := authorityStageBundle(t, out, 1)
	if authority.Lineage == nil || len(authority.Lineage.Successors) != 1 {
		t.Fatalf("lineage = %+v, want one successor branch under the historical intent", authority.Lineage)
	}
	// A hop carries the authored claim as "claim", apart from its traversal direction.
	hops := authority.Lineage.Successors[0].Hops
	if len(hops) != 1 || hops[0].Claim.From != authorityStageWireNode(2) || hops[0].Claim.RelationType != RelationSupersedes {
		t.Fatalf("successor hops = %+v, want one hop carrying the 2 supersedes 1 claim", hops)
	}
}

// The node mapping is injective both ways and refuses a node minted elsewhere
// rather than coercing it into a local memory id.
func TestAuthorityNodeMappingRoundTripsAndRefusesForeignNodes(t *testing.T) {
	node := authorityNodeForMemory("prime", 4212)
	if node.Namespace != "prime" || node.Kind != legacyNodeKind || node.StableID != "4212" {
		t.Fatalf("node = %+v, want prime/memory/4212", node)
	}
	id, ok := authorityMemoryForNode("prime", node)
	if !ok || id != 4212 {
		t.Fatalf("round trip = (%d, %t), want (4212, true)", id, ok)
	}
	if _, ok := authorityMemoryForNode("other", node); ok {
		t.Fatal("another database's node was coerced into a local memory id")
	}
	if _, ok := authorityMemoryForNode("prime", NodeRef{Namespace: "prime", Kind: "agent", StableID: "4212"}); ok {
		t.Fatal("a non-memory node was coerced into a memory id")
	}
}

// Write-fork detection is this owner's: two active exclusionary claims
// from one source of the same relation type is a fork, reported and never resolved.
func TestAuthorityWriteForkFindingsReportsEveryBranch(t *testing.T) {
	claims := []ClassedSemanticEdge{
		authorityStageClaim(1, 2, RelationSupersedes),
		authorityStageClaim(1, 3, RelationSupersedes),
		authorityStageClaim(4, 5, RelationSupersedes),
	}
	findings := AuthorityWriteForkFindings(claims)
	if len(findings) != 1 {
		t.Fatalf("findings = %+v, want exactly the forking source", findings)
	}
	subject, ok := findings[0].SubjectNode()
	if !ok || subject != authorityStageNode(1) {
		t.Fatalf("fork subject = %+v (%t), want node 1", subject, ok)
	}
	if len(findings[0].Nodes) != 2 || len(findings[0].Edges) != 2 {
		t.Fatalf("fork finding = %+v, want both branches reported", findings[0])
	}
}
