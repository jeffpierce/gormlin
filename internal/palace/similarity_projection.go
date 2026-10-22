package palace

// similarity_projection.go — W-native. No quarry provenance header: this file
// is not a port. It declares SimilarityProjection's state and the read side
// of the Projection interface (Stamp, Discard, Footprint) plus the internal
// read helpers the similarity service uses; Rebuild itself — the part that
// keeps the pure parts of the quarry's internal/palace/dbmanager_similarity.go
// (finishSimilarityNeighborhood's shared ordering/TopK/margin/rank shaping and
// projectEngineSimilarity's whole-database pipeline) — is
// similarity_projection_rebuild.go, split at this function boundary to stay
// at or below CLAUDE.md's 300-line file size, per
// contracts/catalog/palace-port-manifest.v1.md §6. Not admitted: the write
// hooks (SimilarityMemoryWritten/Deleted/Archived), projectSimilaritySource's
// per-write VectorSearch path, similarityDeliveryClock and the lock-order
// table it guarded — there is no second writer and no nested lock left to
// order (palace-similarity.v1.md, "State ownership").

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// similarityMaxCohortVectors and similarityRebuildCeiling are this
// projection's own candidate cap (palace-similarity.v1.md, "Bounds",
// ruling 52): at most 8,000 vectors in the scanned cohort per database and a
// 60-second rebuild ceiling, whichever binds first, inside the seam's
// 2,000,000-entry and 64 MiB retention bounds. The exact numbers are the v1
// bound kept for measurement during the witness and re-set only by amendment.
const (
	similarityMaxCohortVectors = 8000
	similarityRebuildCeiling   = 60 * time.Second
)

// similarityBytesPerRecord and similaritySourceOverheadBytes are this
// projection's own ApproxBytes accounting (palace-projection-seam.v1.md:
// "A projection reporting its own Entries and ApproxBytes is accounting for
// what it holds, not measuring the snapshot"): one SimilarityRecord holds an
// int64 target, a float64 score, an int rank, a bool reciprocal and a float64
// margin; the per-source overhead is the map bucket plus the slice header
// for that source's records.
const (
	similarityBytesPerRecord      = 40
	similaritySourceOverheadBytes = 32
)

// SimilarityPolicyReader supplies the live palace.similarity.* knobs and the
// configuration revision they were read at — the ConfigRevision half of
// BuiltUnder (ruling 4). A nil reader falls back to DefaultSimilarityPolicy at
// revision 0, which is the state before the configuration authority owner
// wires a live palace.similarity.* reader in (see this leaf's request to that
// owner in the port brief); a live edit under a wired reader is a discard and
// rebuild through BuiltUnder.ConfigRevision, never a trim of a published
// state.
type SimilarityPolicyReader func(ctx context.Context) (SimilarityPolicy, uint64, error)

// SimilarityCohortReader supplies the caller's pinned embedding profile as a
// VectorCohort (palace-similarity.v1.md, "Identity": "The cohort comes from
// the caller's pinned embedding profile ... the projection never invents
// one"). A nil reader defaults to Store.captureIndexProfile, the same
// pinned-profile capture semantic_search.go and the index worker already use.
// Tests inject a fixed reader so Rebuild needs no live embedding provider.
type SimilarityCohortReader func(ctx context.Context) (VectorCohort, error)

// similarityBuilt is one database's published similarity state.
type similarityBuilt struct {
	generation    Generation
	builtUnder    BuiltUnder
	policy        SimilarityPolicy
	state         ProjectionState
	neighbors     map[int64][]SimilarityRecord
	archived      map[int64]bool
	entries       int
	approxBytes   int64
	builtAt       time.Time
	rebuildMillis int64
}

// SimilarityProjection is the similarity leaf's Projection implementation:
// one instance serves every database, built per database
// (palace-similarity.v1.md, "Identity"). It holds no bytes the Store does not
// already own — every published state is rebuildable from vectors at any
// time — and it never writes.
type SimilarityProjection struct {
	store  *Store
	policy SimilarityPolicyReader
	cohort SimilarityCohortReader
	log    *slog.Logger

	mu    sync.Mutex
	built map[string]*similarityBuilt
}

var _ Projection = (*SimilarityProjection)(nil)

// NewSimilarityProjection returns a similarity projection over store. policy
// may be nil (DefaultSimilarityPolicy at revision 0); cohort may be nil
// (Store.captureIndexProfile); log may be nil (no diagnostics).
func NewSimilarityProjection(store *Store, policy SimilarityPolicyReader, cohort SimilarityCohortReader, log *slog.Logger) *SimilarityProjection {
	return &SimilarityProjection{store: store, policy: policy, cohort: cohort, log: log, built: map[string]*similarityBuilt{}}
}

func (p *SimilarityProjection) ProjectionName() string { return "similarity" }

// Stamp reports what is built for database, its state, and the non-snapshot
// inputs it was built under. Empty means never built.
func (p *SimilarityProjection) Stamp(database string) (Generation, ProjectionState, BuiltUnder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil {
		return Generation{}, ProjectionEmpty, BuiltUnder{}
	}
	return b.generation, b.state, b.builtUnder
}

// Discard drops database's derived state and the bytes behind it.
func (p *SimilarityProjection) Discard(database string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.built, database)
}

// Footprint reports what this projection retains for database, for the Admin
// surface and the bound checks.
func (p *SimilarityProjection) Footprint(database string) ProjectionFootprint {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil {
		return ProjectionFootprint{ProjectionName: "similarity", State: ProjectionEmpty}
	}
	return ProjectionFootprint{
		ProjectionName: "similarity",
		Built:          b.generation,
		State:          b.state,
		Entries:        b.entries,
		ApproxBytes:    b.approxBytes,
		BuiltAt:        b.builtAt.UTC().Format(time.RFC3339Nano),
		RebuildMillis:  b.rebuildMillis,
	}
}

// markStale downgrades a Ready state to Stale after the caller (the
// similarity service) has compared the built stamp against
// CurrentGeneration — the seam's pull-based freshness check, performed at
// most once per served read and never in a loop
// (palace-projection-seam.v1.md, "Rebuild is whole-view in v1").
func (p *SimilarityProjection) markStale(database string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b := p.built[database]; b != nil && b.state == ProjectionReady {
		b.state = ProjectionStale
	}
}

// similarityReadStamp is every wire-relevant field of one built state, read
// under one lock acquisition so a service call never sees two different
// stamps for the same reply.
type similarityReadStamp struct {
	generation  Generation
	state       ProjectionState
	builtUnder  BuiltUnder
	policy      SimilarityPolicy
	builtAt     time.Time
	rebuildMS   int64
	entries     int
	approxBytes int64
}

// readNeighborhood serves one source's built, read-filtered records plus the
// stamp they were built under. ok is false when database has never been
// built.
func (p *SimilarityProjection) readNeighborhood(database string, source int64, opts SimilarityQueryOptions) (records []SimilarityRecord, stamp similarityReadStamp, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil {
		return nil, similarityReadStamp{state: ProjectionEmpty}, false
	}
	visible := similarityVisibleRecords(source, b.neighbors[source], b.archived, opts)
	return visible, similarityReadStamp{generation: b.generation, state: b.state, builtUnder: b.builtUnder, policy: b.policy,
		builtAt: b.builtAt, rebuildMS: b.rebuildMillis, entries: b.entries, approxBytes: b.approxBytes}, true
}

// readStats serves database's built counts plus the stamp they were built
// under. ok is false when database has never been built.
func (p *SimilarityProjection) readStats(database string) (stats SimilarityStats, stamp similarityReadStamp, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil {
		return SimilarityStats{}, similarityReadStamp{state: ProjectionEmpty}, false
	}
	computed := similarityComputeStats(b.neighbors)
	return computed, similarityReadStamp{generation: b.generation, state: b.state, builtUnder: b.builtUnder, policy: b.policy,
		builtAt: b.builtAt, rebuildMS: b.rebuildMillis, entries: b.entries, approxBytes: b.approxBytes}, true
}
