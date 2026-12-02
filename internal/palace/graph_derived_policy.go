package palace

// graph_derived_policy.go — Gormlin-native. How the typed walk admits an edge
// of a DERIVED class (citation references, similarity neighbors). Their
// relation names ("references", "similar") are not authorable relations, so
// the relation registry would refuse them as unknown and the graph would stay
// a datalake (Jeff 2026-12-01 11:39 PT). A derived edge is walkable in both
// directions under any recognized intent, by its class; authored and
// unclassified rows keep the relation policy unchanged. Exclusion of archived
// and superseded nodes happens before ranking at the source
// (similarity_corpus.go) and again in recall's exclusion stage.

import "fmt"

const (
	graphReasonDerivedEdge      = "allowed_derived_edge"
	graphReasonUnclassifiedEdge = "allowed_unclassified_edge"
)

// graphClassWalked reports whether an edge is admitted by its class rather
// than its relation: a derived class, or an unclassified (unlabeled legacy)
// row whose relation the registry does not know as active (Prime ruling R5).
// An unclassified row with an active registered relation keeps that
// relation's policy.
func graphClassWalked(edge ClassedSemanticEdge) bool {
	if edge.Class.IsDerived() {
		return true
	}
	if edge.Class != EdgeClassUnclassified {
		return false
	}
	definition, err := LookupRelationType(edge.RelationType)
	return err != nil || definition.Status != RelationStatusActive
}

// graphEdgeWalkable is the one admission question the walk asks per candidate.
func graphEdgeWalkable(policy GraphWalkPolicy, edge ClassedSemanticEdge, direction EdgeDirection) bool {
	if graphClassWalked(edge) {
		return policy.HopBudget() > 0 && (direction == EdgeDirectionOutgoing || direction == EdgeDirectionIncoming)
	}
	return policy.Walkable(edge.RelationType, direction)
}

// graphHopDecision explains one walked hop, derived classes included, so a
// receipt's evidence names the rule that actually admitted it.
func graphHopDecision(policy GraphExpansionPolicy, hop GraphExpansionHop) GraphExpansionDecision {
	if !graphClassWalked(hop.Edge) {
		return policy.Decide(hop.RelationType, hop.Direction)
	}
	decision := GraphExpansionDecision{RelationType: hop.RelationType, Direction: hop.Direction, Intent: policy.Intent(),
		Classification: RelationClassificationNeutral, HopBudget: policy.HopBudget()}
	if decision.HopBudget == 0 {
		decision.ReasonCode = xpolReasonUnknownIntent
		decision.Reason = fmt.Sprintf("query intent %q is not recognized; graph expansion fails closed", decision.Intent)
		return decision
	}
	decision.Walkable = true
	kind := "derived"
	decision.ReasonCode = graphReasonDerivedEdge
	if !hop.Edge.Class.IsDerived() {
		decision.ReasonCode, kind = graphReasonUnclassifiedEdge, "unlabeled"
	}
	decision.Reason = fmt.Sprintf("%s %s edge %q is walkable %s under %s intent with a %d-hop budget",
		kind, hop.Edge.Class, hop.RelationType, hop.Direction, decision.Intent, decision.HopBudget)
	return decision
}

// graphClaimClassCounts counts the edges offered to a walk per class name,
// derived similar edges under "derived_similarity".
func graphClaimClassCounts(edges []ClassedSemanticEdge) map[string]int {
	counts := make(map[string]int)
	for _, edge := range edges {
		if edge.Class == EdgeClassSimilarity && edge.Provenance.Source == ProvenanceSourceDerived {
			counts[graphDerivedClassName]++
			continue
		}
		counts[edge.Class.String()]++
	}
	return counts
}
