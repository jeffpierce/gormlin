package palace

// graph_walk_index.go - Gormlin-native (gormlin_bugs:589). The part of a
// graph-expanded read that depends on the whole database and not on the seeds:
// every claim lifted, scoped and grouped by node, and the class counts the read
// reports. It is built once per saved state of the database (the Generation,
// the archive scope and the similarity state the claims were read at) and kept
// with whatever already lives that long: the recall corpus for a recall, the
// GraphContextService for the palace_graph expand action. One call then does
// the walk from its seeds and nothing else.

import (
	"maps"
	"sync"
)

// graphWalkIndex is immutable once built.
type graphWalkIndex struct {
	adjacency       map[NodeRef][]walkCandidate
	classCounts     map[string]int
	skippedArchived int
	refusedLifts    int
}

func newGraphWalkIndex(edges []ClassedSemanticEdge, skippedArchived, refusedLifts int) *graphWalkIndex {
	return &graphWalkIndex{adjacency: walkBuildAdjacency(edges), classCounts: graphClaimClassCounts(edges),
		skippedArchived: skippedArchived, refusedLifts: refusedLifts}
}

// counts is a copy the caller may keep or change.
func (x *graphWalkIndex) counts() map[string]int { return maps.Clone(x.classCounts) }

// graphWalkDerivedKey identifies the derived similarity edges an index was
// built with: a rebuilt or incrementally advanced state has a new builtAt, and
// a state that was unavailable differs by its cause.
type graphWalkDerivedKey struct {
	state   string
	builtAt int64
	policy  SimilarityPolicy
	cohort  VectorCohort
}

func graphWalkDerivedKeyOf(d *similarityDerived) graphWalkDerivedKey {
	if d == nil {
		return graphWalkDerivedKey{}
	}
	return graphWalkDerivedKey{state: d.state, builtAt: d.builtAt.UnixNano(), policy: d.policy, cohort: d.cohort}
}

// graphWalkSlot holds the newest index for one state: a read of another state
// replaces it, so at most one index per owner is retained.
type graphWalkSlot struct {
	mu    sync.Mutex
	key   any
	index *graphWalkIndex
}

// get returns the index held for key, building and holding one when the key
// differs. build runs under the slot's lock, so concurrent reads of one new
// state build it once.
func (s *graphWalkSlot) get(key any, build func() (*graphWalkIndex, error)) (*graphWalkIndex, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index != nil && s.key == key {
		return s.index, nil
	}
	index, err := build()
	if err != nil {
		return nil, err
	}
	s.key, s.index = key, index
	return index, nil
}
