// ported from gormlin-app internal/palace/authority_exclusion.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Classification comes from
// the crosslink owner read-only frozen relation table via LookupRelationType
// (rulings R20, R40); EdgeClassSemantic is the Store owner declaration in
// types.go (R35). Never writes Memory.IsArchived.
// divergences: none.
package palace

import (
	"sort"
	"sync"
)

// AuthorityExclusionProjection is the rebuildable search-exclusion view of
// the typed semantic graph. A target is present exactly when an active,
// non-retracted exclusionary claim points at it.
//
// The projection is not an event log and is never persisted as an authored
// claim. Rebuild it from the current semantic-edge snapshot whenever the
// graph changes or a projection rebuild is requested. A zero-value projection
// is ready for use.
//
// This type deliberately does not write Memory.IsArchived. That field is the
// existing manual archive surface; conflating it with this derived view
// would strand an archive when its claiming edge is retracted and would make
// manual and derived state indistinguishable.
type AuthorityExclusionProjection struct {
	mu       sync.RWMutex
	excluded map[NodeRef]struct{}
}

// NewAuthorityExclusionProjection builds a projection from authored semantic
// claims. The input slice is not retained.
func NewAuthorityExclusionProjection(edges []SemanticEdge) *AuthorityExclusionProjection {
	projection := &AuthorityExclusionProjection{}
	projection.Rebuild(edges)
	return projection
}

// NewAuthorityExclusionProjectionFromClassed builds a projection from graph
// rows that carry an explicit storage class. Only EdgeClassSemantic rows are
// considered; citation, similarity, and suggestion rows are not authority
// claims.
func NewAuthorityExclusionProjectionFromClassed(edges []ClassedSemanticEdge) *AuthorityExclusionProjection {
	projection := &AuthorityExclusionProjection{}
	projection.RebuildClassed(edges)
	return projection
}

// Rebuild replaces the complete projection from the supplied semantic-edge
// snapshot. Rebuilding from scratch is intentional: a retracted claim is
// then removed automatically, so no stale derived archive can remain.
func (p *AuthorityExclusionProjection) Rebuild(edges []SemanticEdge) {
	if p == nil {
		return
	}

	excluded := make(map[NodeRef]struct{}, len(edges))
	for _, edge := range edges {
		if authorityExclusionClaimActive(edge) {
			excluded[edge.To] = struct{}{}
		}
	}
	p.replaceExcluded(excluded)
}

// RebuildClassed is the class-aware form of Rebuild. It prevents a row from
// a derived or proposal class from becoming an authority exclusion merely
// because its relation label happens to match.
func (p *AuthorityExclusionProjection) RebuildClassed(edges []ClassedSemanticEdge) {
	if p == nil {
		return
	}

	excluded := make(map[NodeRef]struct{}, len(edges))
	for _, row := range edges {
		if row.Class == EdgeClassSemantic && authorityExclusionClaimActive(row.SemanticEdge) {
			excluded[row.To] = struct{}{}
		}
	}
	p.replaceExcluded(excluded)
}

func (p *AuthorityExclusionProjection) replaceExcluded(excluded map[NodeRef]struct{}) {
	p.mu.Lock()
	p.excluded = excluded
	p.mu.Unlock()
}

// IsExcluded reports whether target is currently excluded from the search
// candidate pool. It does not affect direct lookup by ID or mutate target.
func (p *AuthorityExclusionProjection) IsExcluded(target NodeRef) bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	_, excluded := p.excluded[target]
	p.mu.RUnlock()
	return excluded
}

// ExcludedNodes returns a detached, deterministic snapshot of the excluded
// targets. The order is namespace/kind/stableID order.
func (p *AuthorityExclusionProjection) ExcludedNodes() []NodeRef {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	nodes := make([]NodeRef, 0, len(p.excluded))
	for node := range p.excluded {
		nodes = append(nodes, node)
	}
	p.mu.RUnlock()
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].String() < nodes[j].String() })
	return nodes
}

// AuthorityExclusionStatus keeps manual archive state separate from derived
// authority exclusion. ManualArchived is the persisted Memory.IsArchived
// value; DerivedExcluded comes only from the typed-graph projection.
type AuthorityExclusionStatus struct {
	ManualArchived  bool `json:"manual_archived"`
	DerivedExcluded bool `json:"derived_excluded"`
}

// Status combines this projection with the caller's existing manual archive
// bit without writing either value back to a Memory.
func (p *AuthorityExclusionProjection) Status(target NodeRef, manualArchived bool) AuthorityExclusionStatus {
	return AuthorityExclusionStatus{
		ManualArchived:  manualArchived,
		DerivedExcluded: p.IsExcluded(target),
	}
}

// ExcludedFromSearch applies the archive/exclusion precedence for the search
// candidate pool. Derived exclusion wins: IncludeArchived can reveal a
// manually archived memory, but it never overrides an active authority claim.
// Direct access by ID remains the caller's normal Memory/Engine operation.
func (s AuthorityExclusionStatus) ExcludedFromSearch(includeArchived bool) bool {
	return s.DerivedExcluded || (s.ManualArchived && !includeArchived)
}

// IsSearchCandidate reports whether a memory represented by target may enter
// the search candidate pool under the chosen archive option. It leaves the
// underlying memory untouched.
func (p *AuthorityExclusionProjection) IsSearchCandidate(target NodeRef, manualArchived, includeArchived bool) bool {
	return !p.Status(target, manualArchived).ExcludedFromSearch(includeArchived)
}

func authorityExclusionClaimActive(edge SemanticEdge) bool {
	if edge.Retracted {
		return false
	}

	definition, err := LookupRelationType(edge.RelationType)
	if err != nil || definition.Status != RelationStatusActive ||
		definition.Classification != RelationClassificationExclusionary {
		return false
	}
	return true
}
