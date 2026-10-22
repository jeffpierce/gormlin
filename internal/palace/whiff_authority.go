// ported from gormlin-app internal/palace/whiff_authority.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Authority-aware admission for a whiff candidate set, ported under
// palace-tool-face.v1.md (ruling 47: whiff admission belongs to the face, and
// the whiff stage files port under that owner). The stage itself is unchanged
// value logic over candidates plus a claims snapshot; it reads no View, holds
// no bytes and writes nothing.
//
// Named split for CLAUDE.md's 300-line bound, at a function boundary and
// carrying this same header: whiff_authority_resolve.go holds the two
// exclusionary queries Evaluate asks and the canonical-node walk behind them.
//
// seam adaptation: the quarry's authorityNodeForMemory(id) took a single memory
// id under the package-level "palace" namespace. W's one mapping is
// authorityNodeForMemory(database, id) (authority_projection.go, owned by
// palace-authority-maintenance.v1.md under ruling 33/35), so every node this
// stage mints now carries the candidate's own Database as the namespace. The
// stage stays database-local exactly as the quarry's did — a cohort mixing two
// databases would compare node refs minted from two different id spaces — and
// WhiffCandidate.Database is what supplies the namespace, so the caller's
// obligation is unchanged: candidates and claims from one database.
//
// divergences:
//   - R47 whiff admission belongs to palace-tool-face; recall consumes
//     candidates. This file is the authority gate of that admission, not a
//     second authority stage: CollapseDuplicateResults, ResolveCanonicalHeads
//     and ResolveContradictionResults are imported from the
//     authority-maintenance owner and nothing here re-derives them.
//   - R35 the injective mapping is <database>/memory/<decimal id>, taken from
//     authority_projection.go rather than restated, so a claim lifted by
//     LiftStoredEdge and a node minted here are the same NodeRef.
//   - the quarry's package-local alias newAuthorityWhiffStage (whiff_authority.go:75,
//     a second spelling its own pipeline test used) is not carried: W's pipeline
//     and W's carried test both call NewAuthorityWhiffStage, and a second
//     spelling of one constructor is exactly the duplicate definition CLAUDE.md
//     forbids. Named here rather than silently absent.
package palace

// AuthorityWhiffStage is the wave-4 authority gate for whiff candidates.
//
// WhiffStage.Evaluate is intentionally a per-candidate interface. Authority
// rules are not per-candidate facts, though: whether a superseded memory is
// alone, or whether a duplicate's canonical record is present, depends on the
// other candidates in the same whiff. AuthorityWhiffStage therefore snapshots
// the candidate cohort and the authority claims when it is constructed.
//
// It does not rank candidates and it does not synthesize a missing memory. A
// superseded or duplicate candidate is admitted only when the canonical record
// that would accompany it is already present and independently qualified. A
// contradiction is annotative: no candidate is removed merely for being one
// side of an active contradiction.
type AuthorityWhiffStage struct {
	candidates map[NodeRef]WhiffCandidate
	ordered    []NodeRef
	claims     []ClassedSemanticEdge

	canonicalByNode map[NodeRef]NodeRef
	duplicateError  map[NodeRef]struct{}
	headsByNode     map[NodeRef][]NodeRef

	// contradictionNodes is deliberately informational inside this stage. It
	// records the neutral wave-4 resolution so that the Evaluate path can
	// explicitly preserve both supplied sides rather than accidentally treating
	// a contradiction like an exclusionary relation. There is no contradiction
	// suppression reason in the reserved contract, and no winner is selected.
	contradictionNodes map[NodeRef]struct{}
}

var _ WhiffStage = (*AuthorityWhiffStage)(nil)

// NewAuthorityWhiffStage snapshots one database-local candidate cohort and
// its typed authority claims. The input slices are not retained. Repeated
// candidates with the same memory id are represented by the first occurrence,
// matching the identity semantics of the wave-4 duplicate projection.
func NewAuthorityWhiffStage(candidates []WhiffCandidate, claims []ClassedSemanticEdge) *AuthorityWhiffStage {
	stage := &AuthorityWhiffStage{
		candidates:         make(map[NodeRef]WhiffCandidate, len(candidates)),
		claims:             authorityCloneEdges(claims),
		canonicalByNode:    make(map[NodeRef]NodeRef, len(candidates)),
		duplicateError:     make(map[NodeRef]struct{}),
		headsByNode:        make(map[NodeRef][]NodeRef, len(candidates)),
		contradictionNodes: make(map[NodeRef]struct{}),
	}

	for _, candidate := range candidates {
		node := authorityNodeForMemory(candidate.Database, candidate.MemoryID)
		if _, exists := stage.candidates[node]; exists {
			continue
		}
		stage.candidates[node] = candidate
		stage.ordered = append(stage.ordered, node)
		stage.canonicalByNode[node] = node
	}

	stage.resolveDuplicates()
	stage.resolveSupersessionHeads()
	stage.resolveContradictions()
	return stage
}

// Name implements WhiffStage.
func (s *AuthorityWhiffStage) Name() string { return "authority" }

// Evaluate implements WhiffStage. A successful authority pass intentionally
// carries no admission reason: this stage is a structural gate, not the
// threshold or exact-anchor admission owner. The two authority suppressions
// are explicit and carry the reserved reasons from whiff_contract.go.
func (s *AuthorityWhiffStage) Evaluate(candidate *WhiffCandidate) WhiffDecision {
	decision := WhiffDecision{Stage: "authority", Admit: true}
	if s == nil || candidate == nil {
		// A nil value is not a candidate and cannot be safely mapped to a
		// memory node. There is no reserved authority reason for invalid input;
		// fail closed without claiming that a real candidate was superseded or
		// deduplicated.
		return WhiffDecision{Stage: "authority", Admit: false}
	}

	node := authorityNodeForMemory(candidate.Database, candidate.MemoryID)

	// Contradictions are resolved only to establish the neutral participant
	// set. In particular, this branch has no early return: both supplied sides
	// continue through the two actual exclusionary rules below. That is the
	// important distinction from supersession and duplicate_of.
	if _, contradictory := s.contradictionNodes[node]; contradictory {
		// Deliberately fall through. A contradiction never selects a side.
	}

	if s.isDuplicateOfAnother(node) {
		decision.Admit = false
		decision.Reason = WhiffReasonDuplicateCollapsed
		return decision
	}

	if s.isSupersededAlone(node) {
		decision.Admit = false
		decision.Reason = WhiffReasonSupersededAlone
		decision.Applied = WhiffAdmissionThreshold()
		return decision
	}

	return decision
}

func (s *AuthorityWhiffStage) resolveDuplicates() {
	if len(s.ordered) == 0 {
		return
	}

	candidates := make([]DuplicateCandidate, 0, len(s.ordered))
	for _, node := range s.ordered {
		candidates = append(candidates, DuplicateCandidate{Node: node})
	}
	view, err := CollapseDuplicateResults(candidates, s.claims)
	if err != nil {
		// A fork or cycle has no canonical answer. Do not silently choose a
		// target; fail closed for the affected active duplicate participants.
		for _, claim := range s.claims {
			if !authorityClaimActive(claim, RelationDuplicateOf) {
				continue
			}
			if _, fromPresent := s.candidates[claim.From]; fromPresent {
				s.duplicateError[claim.From] = struct{}{}
			}
			if _, toPresent := s.candidates[claim.To]; toPresent {
				s.duplicateError[claim.To] = struct{}{}
			}
		}
		return
	}

	for _, node := range s.ordered {
		direct, ok := view.Direct(node)
		if !ok {
			// The resolver was given this node, so absence would indicate an
			// internal projection inconsistency. Keep its safe self-canonical
			// default rather than inventing a replacement.
			continue
		}
		s.canonicalByNode[node] = direct.Canonical
	}
}

func (s *AuthorityWhiffStage) resolveSupersessionHeads() {
	for _, node := range s.ordered {
		heads := authoritySortNodes(ResolveCanonicalHeads(node, s.claims))
		if heads != nil {
			heads = append([]NodeRef(nil), heads...)
		}
		s.headsByNode[node] = heads
	}
}

func (s *AuthorityWhiffStage) resolveContradictions() {
	if len(s.ordered) == 0 {
		return
	}

	// ResolveContradictionResults expands across an active contradiction but
	// does not adjudicate either endpoint. Only original cohort nodes are
	// recorded here: a counterpart absent from retrieval cannot be fabricated
	// into a whiff by this per-candidate interface.
	resolution := ResolveContradictionResults(s.ordered, s.claims)
	present := make(map[NodeRef]struct{}, len(s.ordered))
	for _, node := range s.ordered {
		present[node] = struct{}{}
	}
	for _, node := range resolution.Results {
		if _, ok := present[node]; ok {
			s.contradictionNodes[node] = struct{}{}
		}
	}
}
