// ported from gormlin-app internal/palace/whiff_authority.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Named split of whiff_authority.go at a function boundary for CLAUDE.md's
// 300-line bound: this file carries the two exclusionary QUERIES Evaluate asks
// (is this node a duplicate of another, is it superseded and alone) and the
// canonical-node walk behind them; whiff_authority.go carries the stage, its
// construction and its resolution passes. Same header, same seam adaptation and
// same divergences: see whiff_authority.go.
package palace

func (s *AuthorityWhiffStage) isDuplicateOfAnother(node NodeRef) bool {
	if _, failed := s.duplicateError[node]; failed {
		return true
	}

	canonical, resolved := s.canonicalByNode[node]
	if !resolved {
		var unresolved bool
		canonical, unresolved = s.resolveUnknownDuplicate(node)
		if unresolved {
			return s.hasActiveDuplicateClaim(node)
		}
	}
	if canonical == node {
		return false
	}

	// A duplicate is never allowed to stand in for the canonical record. If
	// that canonical candidate is missing, the safe result is zero records from
	// this duplicate identity rather than a noncanonical substitution.
	return true
}

func (s *AuthorityWhiffStage) isSupersededAlone(node NodeRef) bool {
	heads, known := s.headsByNode[node]
	if !known {
		heads = authoritySortNodes(ResolveCanonicalHeads(node, s.claims))
	}
	if authorityIsOwnHead(heads, node) {
		return false
	}

	// Empty heads means the active supersession walk did not terminate (for
	// example, a malformed cycle). It is not safe to inject the old candidate
	// without a resolved canonical head.
	if len(heads) == 0 {
		return true
	}
	for _, head := range heads {
		if !s.canonicalIsWhiffQualified(head) {
			return true
		}
	}
	return false
}

func (s *AuthorityWhiffStage) canonicalIsWhiffQualified(node NodeRef) bool {
	canonical, ok := s.finalCanonicalNode(node)
	if !ok {
		return false
	}
	candidate, ok := s.candidates[canonical]
	if !ok {
		return false
	}
	return candidate.ExactAnchor || candidate.Score >= WhiffAdmissionThreshold()
}

func (s *AuthorityWhiffStage) finalCanonicalNode(node NodeRef) (NodeRef, bool) {
	seen := make(map[NodeRef]struct{})
	for {
		if _, failed := s.duplicateError[node]; failed {
			return NodeRef{}, false
		}
		if _, cycle := seen[node]; cycle {
			return NodeRef{}, false
		}
		seen[node] = struct{}{}

		next, exists := s.canonicalByNode[node]
		if !exists || next == node {
			return node, true
		}
		node = next
	}
}

func (s *AuthorityWhiffStage) resolveUnknownDuplicate(node NodeRef) (NodeRef, bool) {
	view, err := CollapseDuplicateResults(
		[]DuplicateCandidate{{Node: node}}, s.claims,
	)
	if err != nil {
		return NodeRef{}, true
	}
	direct, ok := view.Direct(node)
	if !ok {
		return NodeRef{}, true
	}
	return direct.Canonical, false
}

func (s *AuthorityWhiffStage) hasActiveDuplicateClaim(node NodeRef) bool {
	for _, claim := range s.claims {
		if authorityClaimActive(claim, RelationDuplicateOf) &&
			(claim.From == node || claim.To == node) {
			return true
		}
	}
	return false
}
