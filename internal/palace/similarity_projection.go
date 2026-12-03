package palace

// similarity_projection.go — Gormlin-native; nothing ported, so no provenance
// header. It declares SimilarityProjection's state and the read side
// of the Projection interface (Stamp, Discard, Footprint) plus the internal
// read helpers the similarity service uses; Rebuild itself — the part that
// keeps the pure parts of the earlier implementation's similarity manager
// (finishSimilarityNeighborhood's shared ordering/TopK/margin/rank shaping and
// projectEngineSimilarity's whole-database pipeline) — is
// similarity_projection_rebuild.go, split at this function boundary to stay
// at or below the 300-line file limit. Not admitted: the write
// hooks (SimilarityMemoryWritten/Deleted/Archived), projectSimilaritySource's
// per-write VectorSearch path, similarityDeliveryClock and the lock-order
// table it guarded — there is no second writer and no nested lock left to
// order. The per-write update itself is back, Gormlin-native: a diff of the
// eligible cohort against the state's own fingerprints
// (similarity_incremental.go), announced by the Store's write hook
// (similarity_write_hook.go) and also run by any current read that finds the
// state behind (Jeff 2026-12-01 12:45 PT, Option C).

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityBytesPerRecord and similaritySourceOverheadBytes are this
// projection's own ApproxBytes accounting (a projection reporting its own
// Entries and ApproxBytes is accounting for what it holds, not measuring the
// snapshot): one SimilarityRecord holds an
// int64 target, a float64 score, an int rank, a bool reciprocal and a float64
// margin; the per-source overhead is the map bucket plus the slice header
// for that source's records.
const (
	similarityBytesPerRecord      = 40
	similaritySourceOverheadBytes = 32
)

// SimilarityPolicyReader supplies the live palace.similarity.* knobs and the
// configuration revision they were read at — the ConfigRevision half of
// BuiltUnder. A nil reader falls back to DefaultSimilarityPolicy at
// revision 0, which is the state before the configuration authority owner
// wires a live palace.similarity.* reader in; a live edit under a wired
// reader is a discard and rebuild through BuiltUnder.ConfigRevision, never a
// trim of a published state.
type SimilarityPolicyReader func(ctx context.Context) (SimilarityPolicy, uint64, error)

// SimilarityCohortReader supplies the caller's pinned embedding profile as a
// VectorCohort (the cohort comes from the caller's pinned embedding profile;
// the projection never invents one). A nil reader defaults to the network-free
// persisted pin for the configured model (index_coverage_pin.go); nothing is
// embedded to learn a cohort.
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
	onDemand      bool
	stats         SimilarityStats
	identity      uint64
	file          *similarityFileState
	coverage      *seam.PalaceScopedIndexCoverageReply
	builtAt       time.Time
	rebuildMillis int64
	// raw and corpus are set only on a maintained in-memory state: every
	// source's pre-margin top-K and the eligible corpus it was scored from
	// (similarity_state.go). savedDigest is the generation last saved to disk.
	raw         map[int64][]similarityCandidate
	corpus      *similarityCorpus
	savedDigest string
}

// SimilarityProjection is the similarity leaf's Projection implementation:
// one instance serves every database, built per database
// It holds no bytes the Store does not
// already own — every published state is rebuildable from vectors at any
// time — and it never writes.
type SimilarityProjection struct {
	store  *Store
	policy SimilarityPolicyReader
	cohort SimilarityCohortReader
	log    *slog.Logger

	mu           sync.Mutex
	built        map[string]*similarityBuilt
	gates        map[string]*similarityRebuildGate
	epochs       map[string]*similarityEpoch
	epochUsers   map[string]int
	nextIdentity uint64
	closed       bool
	coverage     *IndexCoverage

	// writes is the per-write catch-up worker's state (similarity_write_hook.go),
	// under its own writeMu, never held with mu or the Store's mutex.
	writeMu sync.Mutex
	writes  similarityWrites

	// jobs are the background full builds, one per database, under mu
	// (similarity_async.go); jobsRunning lets Close wait for them to stop.
	jobs        map[string]*similarityJob
	jobsRunning sync.WaitGroup
	retired     map[string]string
	failed      map[string]*similarityFailure // the last failed build per database, under mu (similarity_async_retain.go)
	// saveMu orders saving a state's copy against removing it (Discard).
	saveMu sync.Mutex
}

var _ Projection = (*SimilarityProjection)(nil)

// NewSimilarityProjection returns a similarity projection over store. policy
// may be nil (DefaultSimilarityPolicy at revision 0); cohort may be nil
// (the network-free persisted pin for the configured model); log may be nil (no
// diagnostics).
func NewSimilarityProjection(store *Store, policy SimilarityPolicyReader, cohort SimilarityCohortReader, log *slog.Logger) *SimilarityProjection {
	p := &SimilarityProjection{store: store, policy: policy, cohort: cohort, log: log, built: map[string]*similarityBuilt{}}
	if store != nil && !store.registerSimilarityProjection(p) {
		p.closed = true
	}
	return p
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
	if job := p.jobs[database]; job != nil {
		job.cancel()
	}
	p.invalidateSimilarityEpochLocked(database)
	if gate := p.gates[database]; gate != nil {
		gate.discarded = true
	}
	old := p.built[database]
	delete(p.built, database)
	p.compactSimilarityBuiltLocked()
	file := p.retireSimilarityLocked(old)
	forgot := p.failed[database] // a discarded database answers no old failure
	delete(p.failed, database)
	p.mu.Unlock()
	p.closeSimilarityFile(file)
	p.removeSaved(database)
	if forgot != nil {
		p.diagnostic("info", "discard", database, forgot.generation, time.Now(), "failure_forgotten", forgot.cause,
			"operation_id", forgot.operationID, "attempt", forgot.attempt, "effect", "the next read starts a fresh build; no backoff")
	}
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
// most once per served read and never in a loop (rebuild is whole-view in v1).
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
	b := p.built[database]
	if b == nil {
		p.mu.Unlock()
		return nil, similarityReadStamp{state: ProjectionEmpty}, false
	}
	stamp = similarityReadStamp{generation: b.generation, state: b.state, builtUnder: b.builtUnder, policy: b.policy,
		builtAt: b.builtAt, rebuildMS: b.rebuildMillis, entries: b.entries, approxBytes: b.approxBytes}
	file := b.file
	if file == nil {
		opts.ReciprocalOnly = opts.ReciprocalOnly || b.policy.RequireReciprocal
		visible := similarityVisibleRecords(source, b.neighbors[source], b.archived, opts)
		p.mu.Unlock()
		return visible, stamp, true
	}
	file.readers++
	p.mu.Unlock()
	defer p.releaseSimilarity(file)
	visible, err := file.backing.read(context.Background(), source, opts)
	return visible, stamp, err == nil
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
	computed := b.stats
	if b.file == nil && !b.onDemand && b.corpus == nil {
		computed = similarityComputeStats(b.neighbors)
	}
	return computed, similarityReadStamp{generation: b.generation, state: b.state, builtUnder: b.builtUnder, policy: b.policy,
		builtAt: b.builtAt, rebuildMS: b.rebuildMillis, entries: b.entries, approxBytes: b.approxBytes}, true
}
