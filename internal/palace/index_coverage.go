package palace

// index_coverage.go — the index-coverage projection: "how much of this
// database is embedded, and under which cohort". Gormlin-native; nothing
// ported into it.
//
// It answers over the seam's View only (projection.go): one EachVector pass
// over the pinned cohort for embedded, one EachMemory pass over the same
// View for memories, archived, foundational, missing, legacy_unrecorded and
// non_finite. It owns no bytes, has no mutation path, bumps no access
// counter, and never re-embeds or repairs. Rebuild is whole-view and
// deterministic; Stamp reports BuiltUnder{Cohort, ConfigRevision} so a
// cohort or config change is a discard, never a stale-as-ready.
//
// The pinned cohort and configuration revision a coverage read counts against
// are configuration, not snapshot state (projection.go's VectorCohort rule), and
// resolving them by asking an embedding provider on every read would make a
// coverage read a network operation the contract forbids ("no re-embed").
// SetPinnedCohort is this projection's injection point for that cheap, cached
// value, the same shape Store.SetEmbeddingConfigReader uses for EmbeddingConfig,
// so Rebuild only ever reads memory and vector state. The
// network-free source that fills it is index_coverage_pin.go's
// PinnedCohortFromStore, reading the embedding profile the Store already persisted
// on its index runs and embed receipts; the composition root resolves it per read
// (cmd/gormlin/palace_maintenance.go).

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexCoverageSampleCap bounds both the retained sample and the page a read
// may request: the sample_limit
// is 0..100, so retaining more than 100 ascending IDs per category would hold
// an ID list large enough to be a second index, which the contract forbids.
const indexCoverageSampleCap = 100

// indexCoverageCounts is the built state's counts. OtherCohorts is sorted by
// vectorCohortLess, deterministic across two rebuilds of one Generation.
type indexCoverageCounts struct {
	Memories, Archived, Foundational int
	Embedded, Missing                int
	LegacyUnrecorded, NonFinite      int
	// EmbeddedArchived is the archived subset OF THE PINNED COHORT, counted in
	// the same EachVector pass Embedded is, from the archived flag that pass
	// carries. Archived above is snapshot-wide and answers a different
	// question ("how much of this database is archived"); this answers "how much
	// of what is embedded under the pinned cohort is archived", which is the
	// number the similarity reply's `cohort_archived` names. Before it existed
	// the EachVector pass received the flag and discarded it, so
	// cmd/gormlin/palace_similarity_coverage.go had to fill cohort_archived with
	// the snapshot-wide count and say so as a DIVERGENCE; this closes that.
	EmbeddedArchived int
	OtherCohorts     []VectorCohortStat
}

type indexCoverageState struct {
	generation    Generation
	builtUnder    BuiltUnder
	state         ProjectionState
	counts        indexCoverageCounts
	missingSample []int64
	legacySample  []int64
	builtAt       time.Time
	rebuildMillis int64
}

// IndexCoverage is the ProjectionName "index_coverage" implementation: one
// rebuilt state per explicitly named database.
type IndexCoverage struct {
	log *slog.Logger

	mu             sync.Mutex
	cohort         VectorCohort
	configRevision uint64
	pinSet         bool
	states         map[string]*indexCoverageState
	gates          map[string]*indexCoverageGate

	opSeq atomic.Uint64
}

// nextOperation is a process-local correlation counter for the projection_read
// diagnostic; it is never persisted and never doubles as receipt identity.
func (p *IndexCoverage) nextOperation() uint64 { return p.opSeq.Add(1) }

var _ Projection = (*IndexCoverage)(nil)

// NewIndexCoverage returns an empty projection. log may be nil.
func NewIndexCoverage(log *slog.Logger) *IndexCoverage {
	return &IndexCoverage{log: log, states: map[string]*indexCoverageState{}}
}

// SetPinnedCohort is the injection point described in the file header: the
// cohort and configuration revision the next Rebuild counts against.
// Changing it does not itself discard already-built state — a caller that
// wants an immediate re-count under the new pins calls Read with
// freshness=current, matching the "cohort or config change is a discard on
// its next Stamp comparison" rule, which Read enforces by
// rebuilding rather than by this setter reaching into built state.
func (p *IndexCoverage) SetPinnedCohort(cohort VectorCohort, configRevision uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pinSet && configRevision < p.configRevision {
		return
	}
	p.cohort, p.configRevision = cohort, configRevision
	p.pinSet = true
}

func (p *IndexCoverage) ProjectionName() string { return "index_coverage" }

func (p *IndexCoverage) Stamp(database string) (Generation, ProjectionState, BuiltUnder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.states[database]
	if !ok {
		return Generation{}, ProjectionEmpty, BuiltUnder{}
	}
	return st.generation, p.coverageStateLocked(st), st.builtUnder
}

// Rebuild is whole-view and deterministic: it never writes to the Store,
// never persists its result, and never calls another projection's Rebuild.
func (p *IndexCoverage) Rebuild(ctx context.Context, view View) error {
	if view == nil {
		return projectionUnavailable("The Palace index coverage view is unavailable.", CauseProjectionUnavailable)
	}
	p.mu.Lock()
	pin := BuiltUnder{Cohort: p.cohort, ConfigRevision: p.configRevision}
	p.mu.Unlock()
	release, err := p.enterCoverage(ctx, view.Database())
	if err != nil {
		return err
	}
	defer release()
	st, err := p.buildCoverage(ctx, view, pin)
	if err != nil {
		return err
	}
	published, cause, err := p.publishCoverage(ctx, view.Database(), st)
	if err == nil && !published && p.log != nil {
		p.log.Info("palace coverage rebuild retained held snapshot", "module", string(seam.ModulePalaceIndexCoverage),
			"operation", "projection_rebuild", "database", coverageLogIdentifier(view.Database()),
			"generation", st.generation.Sequence, "config_revision", st.builtUnder.ConfigRevision,
			"cause", cause, "effect", "held snapshot not published", "receipt", true)
	}
	return err
}

// Discard drops one database's derived state and the bytes behind it.
func (p *IndexCoverage) Discard(database string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if gate := p.gates[database]; gate != nil {
		gate.discarded = true
	}
	delete(p.states, database)
}

func (p *IndexCoverage) Footprint(database string) ProjectionFootprint {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.states[database]
	if !ok {
		return ProjectionFootprint{ProjectionName: "index_coverage", State: ProjectionEmpty}
	}
	entries, approx := indexCoverageFootprint(st)
	return ProjectionFootprint{ProjectionName: "index_coverage", Built: st.generation, State: p.coverageStateLocked(st),
		Entries: entries, ApproxBytes: approx, BuiltAt: st.builtAt.Format(time.RFC3339Nano), RebuildMillis: st.rebuildMillis}
}

// coverageStateLocked reports the retained state's relationship to the live
// pin without mutating it: existing readers may still hold the old state.
func (p *IndexCoverage) coverageStateLocked(st *indexCoverageState) ProjectionState {
	if st.state == ProjectionReady && p.pinSet && st.builtUnder != (BuiltUnder{Cohort: p.cohort, ConfigRevision: p.configRevision}) {
		return ProjectionStale
	}
	return st.state
}

// Read answers one coverage request. freshness=current rebuilds first or
// refuses; freshness=stamped answers from the built Generation and names it,
// never touching the Store beyond the catalog name check every freshness
// needs to tell an absent database (projection_unavailable) from one that
// simply has not been rebuilt yet (state empty, honestly reported, never a
// zeroed report standing in for "could not read the database").
func (p *IndexCoverage) Read(ctx context.Context, source ProjectionSource, req seam.PalaceIndexCoverageQuery) (seam.PalaceIndexCoverageReply, error) {
	if p == nil {
		return seam.PalaceIndexCoverageReply{}, projectionUnavailable("The Palace index coverage projection is unavailable.", "store_unavailable")
	}
	p.mu.Lock()
	cohort, revision := p.cohort, p.configRevision
	p.mu.Unlock()
	return p.ReadPinned(ctx, source, req, cohort, revision)
}

// ReadPinned binds one request to its own configuration rather than a later
// caller's mutable pin. The returned generation belongs to this request.
func (p *IndexCoverage) ReadPinned(ctx context.Context, source ProjectionSource, req seam.PalaceIndexCoverageQuery, cohort VectorCohort, revision uint64) (result seam.PalaceIndexCoverageReply, readErr error) {
	started := time.Now()
	op := p.coverageReadOperation()
	defer func() {
		if readErr != nil {
			p.diagnosticReadFailure(op, req.Database, req.Freshness, req.SampleLimit, revision, cohort, started, readErr)
		}
	}()
	if p == nil || source == nil {
		return seam.PalaceIndexCoverageReply{}, projectionUnavailable("The Palace index coverage projection is unavailable.", "store_unavailable")
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceIndexCoverageReply{}, err
	}
	database := strings.TrimSpace(req.Database)
	freshness := req.Freshness
	if freshness == "" {
		freshness = string(FreshnessStamped)
	}
	if database == "" || req.SampleLimit < 0 || req.SampleLimit > indexCoverageSampleCap ||
		(freshness != string(FreshnessCurrent) && freshness != string(FreshnessStamped)) {
		return seam.PalaceIndexCoverageReply{}, projectionRefused("The Palace index coverage request is invalid.", "invalid_request")
	}
	names, err := source.DatabaseNames(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return seam.PalaceIndexCoverageReply{}, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return seam.PalaceIndexCoverageReply{}, err
		}
		return seam.PalaceIndexCoverageReply{}, projectionUnavailable("The Palace catalog is unavailable.", CauseProjectionUnavailable)
	}
	if !slices.Contains(names, database) {
		// REFUSE BEFORE PUBLISHING: an uncatalogued name gets a reply and
		// NO p.states entry. The Unavailable marker this branch used to publish let
		// any caller mint one map entry per arbitrary string, growing the map without
		// bound, and nothing consumed it: the caller already holds the typed refusal.
		// The bound is ONE ENTRY PER CATALOGUED DATABASE.
		return seam.PalaceIndexCoverageReply{}, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	if freshness == string(FreshnessCurrent) {
		return p.readCurrentCoverage(ctx, source, database, BuiltUnder{Cohort: cohort, ConfigRevision: revision}, req.SampleLimit, op, started)
	}
	release, err := p.enterCoverage(ctx, database)
	if err != nil {
		return seam.PalaceIndexCoverageReply{}, err
	}
	defer release()
	p.mu.Lock()
	st, ok := p.states[database]
	p.mu.Unlock()
	if !ok {
		st = &indexCoverageState{state: ProjectionEmpty}
	}
	if st.state == ProjectionUnavailable {
		return seam.PalaceIndexCoverageReply{}, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceIndexCoverageReply{}, err
	}
	if st.state == ProjectionReady && st.builtUnder != (BuiltUnder{Cohort: cohort, ConfigRevision: revision}) {
		copy := *st
		copy.state = ProjectionStale
		st = &copy
	}
	reply := p.reply(database, st, req.SampleLimit)
	if err := ctx.Err(); err != nil {
		return seam.PalaceIndexCoverageReply{}, err
	}
	p.diagnosticRead(op, database, freshness, req.SampleLimit, st, reply.CoveragePercent, started)
	return reply, nil
}
