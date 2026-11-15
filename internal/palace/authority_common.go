// ported from the earlier implementation.
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Shared claim predicate,
// detaching clone and total sort key over ClassedSemanticEdge values; reads no
// View and owns no bytes. authorityEdgeSortKey is imported from here by the
// crosslink owner graph_path_walk.go (manifest, palace-crosslink section).
// divergences: authorityClaimActive, authoritySortEdges and authoritySortNodes
// port with the file but have no v1 caller yet: their callers are the authority
// projections (heads, forks, lineage, amendments, contradictions, duplicates)
// that land with the rest of palace-authority-maintenance. They are kept rather
// than trimmed so those projections import one definition instead of growing a
// private copy. The earlier tests authority_eval_test.go and
// authority_bundle_contracts_test.go are NOT carried: both assert through those
// unported projections and the earlier Engine, so they have nothing here to
// assert against yet; they travel with the projections.
package palace

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// Shared primitives for the typed authority layer. Every authority projection
// (exclusion, heads, forks, lineage, amendments, contradictions, duplicates)
// reads the same authored claims, so it reads them through the same predicate,
// the same detaching copy, and the same deterministic key. Ten near-identical
// private copies of these three operations is how the projections drift apart.
//
// NodeRef.String is the single node key: NewNodeRef forbids the separator in
// every part, so the canonical string is injective and needs no second
// encoding.

// authorityClaimActive reports whether row is an active authored claim of
// relationType. Only EdgeClassSemantic rows are authored claims; citation and
// similarity rows are derived projections and a suggestion row is an
// unaccepted proposal, so none of them can carry authority merely by having a
// matching relation label. Retraction is the only activity filter applied:
// validity timestamps are retained on the claim but never interpreted here,
// which is what keeps these projections clock-free.
func authorityClaimActive(row ClassedSemanticEdge, relationType string) bool {
	return row.Class == EdgeClassSemantic &&
		row.RelationType == relationType &&
		!row.Retracted
}

// authorityCloneEdge returns a copy of row with its mutable fields detached.
// Evidence and ValidUntil are the only reference-typed fields on a claim; a
// projection that copies the struct without them hands callers a value that
// still aliases the caller's own input.
func authorityCloneEdge(row ClassedSemanticEdge) ClassedSemanticEdge {
	clone := row
	if row.Evidence != nil {
		clone.Evidence = append([]string(nil), row.Evidence...)
	}
	if row.ValidUntil != nil {
		validUntil := *row.ValidUntil
		clone.ValidUntil = &validUntil
	}
	return clone
}

// authorityCloneEdges detaches a whole slice. A nil input stays nil so an
// "absent" claim set stays distinguishable from an empty one.
func authorityCloneEdges(rows []ClassedSemanticEdge) []ClassedSemanticEdge {
	if rows == nil {
		return nil
	}
	cloned := make([]ClassedSemanticEdge, len(rows))
	for index, row := range rows {
		cloned[index] = authorityCloneEdge(row)
	}
	return cloned
}

// authorityEdgeSortKey is the total order over authored claims used wherever
// an authority projection needs stable output. It covers every field of a
// claim, so two claims share a key only when they are equal, and it is built
// from stored data alone — no wall clock, no arrival order, no rank.
//
// Ordering by this key is a presentation decision. It is never a ranking, a
// freshness signal, or an authority decision.
func authorityEdgeSortKey(row ClassedSemanticEdge) string {
	validUntil := ""
	if row.ValidUntil != nil {
		validUntil = row.ValidUntil.UTC().Format(time.RFC3339Nano)
	}
	retracted := "0"
	if row.Retracted {
		retracted = "1"
	}

	var builder strings.Builder
	for _, part := range []string{
		row.From.String(),
		row.To.String(),
		row.RelationType,
		row.ValidFrom.UTC().Format(time.RFC3339Nano),
		validUntil,
		strconv.FormatUint(uint64(row.Class), 10),
		retracted,
		string(row.Provenance.Source),
		row.Provenance.Actor,
		row.Provenance.CreatedAt.UTC().Format(time.RFC3339Nano),
		strconv.FormatFloat(row.Confidence, 'g', -1, 64),
		strconv.FormatBool(row.Clamped),
		strconv.FormatFloat(row.StoredStrength, 'g', -1, 64),
	} {
		builder.WriteString(part)
		builder.WriteByte(0)
	}
	for _, evidence := range row.Evidence {
		builder.WriteString(evidence)
		builder.WriteByte(0)
	}
	return builder.String()
}

// authoritySortEdges orders rows in place by authorityEdgeSortKey.
func authoritySortEdges(rows []ClassedSemanticEdge) {
	sort.SliceStable(rows, func(left, right int) bool {
		return authorityEdgeSortKey(rows[left]) < authorityEdgeSortKey(rows[right])
	})
}

// authoritySortNodes returns a detached copy of nodes in canonical NodeRef
// order. Repeated nodes are preserved: collapsing them here would silently
// drop a branch that a caller is entitled to see.
func authoritySortNodes(nodes []NodeRef) []NodeRef {
	if nodes == nil {
		return nil
	}
	sorted := make([]NodeRef, len(nodes))
	copy(sorted, nodes)
	sort.SliceStable(sorted, func(left, right int) bool {
		return sorted[left].String() < sorted[right].String()
	})
	return sorted
}
