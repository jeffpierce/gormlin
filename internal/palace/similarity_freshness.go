package palace

// similarity_freshness.go — ruling 4's other half for the similarity
// projection: whether a built state's NON-SNAPSHOT inputs still exist.
//
// W-native; no quarry provenance. The quarry's similarity index was keyed on a
// revision counter it bumped on write
// (quarry internal/palace/dbmanager_similarity.go's ErrStaleSimilarityRevision)
// and had no notion of a configuration revision or an embedding cohort at all,
// so there is nothing to lift; the whole idea being implemented here is the
// projection seam's.
//
// Named split of internal/palace/similarity_service.go at the freshness
// boundary, for CLAUDE.md's 300-line bound. similarity_service.go's
// ensureFreshness documents WHY a policy change is a discard rather than a
// stale-as-ready; this file is the comparison itself, and it lives on the
// PROJECTION rather than the service because the projection is what holds
// BuiltUnder and what reads the two live sources.
//
// The one rule: compare what the NEXT rebuild would be built under against what
// the CURRENT state was built under, and report a difference. It resolves the
// live policy and cohort through the projection's own readers — the same two
// calls Rebuild makes at its start — so there is exactly one definition of "the
// current inputs" and a drift between the check and the rebuild is impossible.
//
// A reader that FAILS is not a change. An unreadable authority or an
// unresolvable cohort pin says nothing about whether the built state's inputs
// still exist, and discarding a good state because a read failed would throw
// away an answer over a transient. The rebuild path already refuses by name when
// it cannot resolve either one (similarity_projection_rebuild.go), which is
// where that condition belongs.

import "context"

// builtUnderChanged reports whether the live policy or cohort differs from the
// inputs one database's built state was stamped with. A database with no built
// state has no inputs to compare and is never a change: discarding nothing is
// not a decision.
//
// The POLICY is compared on BOTH halves, values and configuration revision, and
// either difference is a change. Values alone would treat an edit-and-revert as
// no change, which is defensible but means a reply's config_revision can name a
// revision the state was not built at; the revision alone would make any
// unrelated configuration edit a whole-corpus rebuild. Requiring both to match is
// the only comparison under which a served reply's Policy and ConfigRevision are
// simultaneously true of the state it describes.
//
// A reader that FAILS is not a change — see the file header.
func (p *SimilarityProjection) builtUnderChanged(ctx context.Context, database string) bool {
	if p == nil {
		return false
	}
	builtPolicy, built, ok := p.builtInputs(database)
	if !ok {
		return false
	}
	if policy, configRevision, err := p.resolvePolicy(ctx); err == nil {
		if policy != builtPolicy || configRevision != built.ConfigRevision {
			return true
		}
	}
	if cohort, err := p.resolveCohort(ctx); err == nil && cohort != built.Cohort {
		return true
	}
	return false
}

// builtInputs reads one database's built policy and BuiltUnder together under one
// lock. They are read together because a comparison against a policy from one
// state and a revision from another would be a comparison against a state that
// never existed. The policy is beside BuiltUnder rather than inside it because
// BuiltUnder is the seam's shape and carries a revision, not a leaf's knobs.
//
// The lock is released before builtUnderChanged calls resolvePolicy or
// resolveCohort: those readers call out to the configuration authority and the
// Store's pinned profile, and holding a projection lock across either is the
// nested-lock rule the whole seam exists to avoid.
func (p *SimilarityProjection) builtInputs(database string) (SimilarityPolicy, BuiltUnder, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.built[database]
	if state == nil {
		return SimilarityPolicy{}, BuiltUnder{}, false
	}
	return state.policy, state.builtUnder, true
}
