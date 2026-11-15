// ported from the earlier implementation.
// ported 2026-09-21
// Projection half of the earlier authority stage. The post-gate stage half
// is authority_stage.go plus authority_stage_collapse.go; all three carry this
// same header, because they split one earlier file.
//
// seam adaptation: Engine.authorityClaims (a read lock over e.outEdges with
// classAwareEdgeDedupKey deduplication) becomes claim adaptation over a View,
// through GraphAndAuthorityClaims (recall_graph_stage_claims.go), which
// View.EachEdge already yields once per logical row in deterministic order — so
// the manual dedup is dropped as redundant rather than reimplemented, and the
// earlier authorityClaimFromEdge is replaced by LiftStoredEdge, the crosslink
// owner's one identity bridge. Added around it: the
// Projection interface
// (ProjectionName/Stamp/Rebuild/Discard/Footprint), with Stamp returning
// BuiltUnder — a cohort or config change is a discard, never a
// stale-as-ready. The node-id mapping is kept both ways.
//
// divergences:
//   - this projection is Digest-keyed, not GraphRevision-keyed: it reads memory
//     archive state as well as edge rows, so it keys freshness on Digest.
package palace

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// authorityProjectionName is the projection name one instance per Store answers
// under, with state per explicitly named database.
const authorityProjectionName = "authority"

// authorityBytesPerClaim and authorityBytesPerExcluded are this projection's own
// ApproxBytes accounting — what it holds, not a snapshot measurement. A retained
// ClassedSemanticEdge carries two NodeRefs (six string headers), a relation
// label, a provenance triple, a float64, two times and a class; the excluded set
// holds one int64 key per map bucket.
const (
	authorityBytesPerClaim    = 320
	authorityBytesPerExcluded = 24
)

// authorityNodeForMemory is the injective memory-id -> NodeRef mapping. Both
// halves live here so a NodeRef minted by the stage always parses back to the
// memory it names.
//
// database is the NodeRef namespace, and no longer a divergence: authority
// node identity is `<database>/memory/<decimal id>`, because the earlier join,
// the crosslink lift, the recall stage and the citations MemoryRef all carry the
// database.
func authorityNodeForMemory(database string, id int64) NodeRef {
	return NodeRef{
		Namespace: database,
		Kind:      legacyNodeKind,
		StableID:  strconv.FormatInt(id, 10),
	}
}

// authorityMemoryForNode inverts authorityNodeForMemory. A node minted
// elsewhere — another database's adapter, a hand-written claim — reports false
// rather than being coerced into a local memory id.
func authorityMemoryForNode(database string, ref NodeRef) (int64, bool) {
	if ref.Namespace != database || ref.Kind != legacyNodeKind {
		return 0, false
	}
	id, err := strconv.ParseInt(ref.StableID, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// authorityBuilt is one database's published authority state. Everything in it
// is copied out of the View, so nothing is held past that View's Generation.
type authorityBuilt struct {
	generation    Generation
	builtUnder    BuiltUnder
	state         ProjectionState
	claims        []ClassedSemanticEdge
	excluded      map[int64]struct{}
	forkHeads     []AuthorityReceipt
	writeForks    []AuthorityReceipt
	collapse      string
	collapseCause string
	skippedRows   int
	forkCycles    int
	entries       int
	approxBytes   int64
	builtAt       time.Time
	rebuildMillis int64
}

// AuthorityProjection is the authority leaf's Projection implementation: one
// instance serves every database, built per explicitly named database. It owns
// no bytes — every published state is rebuildable from the snapshot's edge and
// memory rows — and it never writes.
type AuthorityProjection struct {
	source ProjectionSource
	log    *slog.Logger

	mu    sync.Mutex
	built map[string]*authorityBuilt
	gates map[string]*authorityRebuildGate
}

var (
	_ Projection               = (*AuthorityProjection)(nil)
	_ RecallAuthorityExclusion = (*AuthorityProjection)(nil)
)

// NewAuthorityProjection returns the authority projection over source. log may
// be nil (no diagnostics); source may be nil for a pure value-level caller that
// only ever calls Rebuild with a View it acquired itself.
func NewAuthorityProjection(source ProjectionSource, log *slog.Logger) *AuthorityProjection {
	if log == nil {
		log = slog.Default()
	}
	return &AuthorityProjection{source: source, log: log, built: map[string]*authorityBuilt{}}
}

func (p *AuthorityProjection) ProjectionName() string { return authorityProjectionName }

// Stamp reports what is built for database, its state, and the non-snapshot
// inputs it was built under. Empty means never built.
func (p *AuthorityProjection) Stamp(database string) (Generation, ProjectionState, BuiltUnder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	built := p.built[database]
	if built == nil {
		return Generation{}, ProjectionEmpty, BuiltUnder{}
	}
	return built.generation, built.state, built.builtUnder
}

// Discard drops database's derived state and the bytes behind it.
func (p *AuthorityProjection) Discard(database string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if gate := p.gates[database]; gate != nil {
		gate.discarded = true
	}
	delete(p.built, database)
}

// Footprint reports what this projection retains for database.
func (p *AuthorityProjection) Footprint(database string) ProjectionFootprint {
	p.mu.Lock()
	defer p.mu.Unlock()
	built := p.built[database]
	if built == nil {
		return ProjectionFootprint{ProjectionName: authorityProjectionName, State: ProjectionEmpty}
	}
	return ProjectionFootprint{
		ProjectionName: authorityProjectionName,
		Built:          built.generation,
		State:          built.state,
		Entries:        built.entries,
		ApproxBytes:    built.approxBytes,
		BuiltAt:        built.builtAt.UTC().Format(time.RFC3339Nano),
		RebuildMillis:  built.rebuildMillis,
	}
}

// Rebuild reads view whole and publishes authority state stamped with that
// View's Generation. It is deterministic: every projection inside it sorts by
// the shared total claim key built from stored data alone, so two rebuilds over
// one Generation produce identical state. It writes nothing, persists nothing,
// and calls no other projection's Rebuild.
func (p *AuthorityProjection) Rebuild(ctx context.Context, view View) error {
	published, err := p.rebuildHeld(ctx, view, nil)
	if err != nil {
		return err
	}
	if !published {
		return authorityRebuildStale()
	}
	return nil
}

// rebuildHeld hands the exact result to consume while its database gate is
// held. Older held views can answer their audit without replacing newer state.
func (p *AuthorityProjection) rebuildHeldWithinLimits(ctx context.Context, view View, consume func(*authorityBuilt) error, maxEntries int, maxBytes int64) (bool, error) {
	if view == nil {
		return false, projectionUnavailable("The Palace authority projection has no view to rebuild from.", CauseProjectionUnavailable)
	}
	database, generation := view.Database(), view.Generation()
	if database == "" || generation.Database != database {
		return false, projectionUnavailable("The Palace authority view identity is invalid.", CauseProjectionUnavailable)
	}
	release, err := p.enterAuthorityRebuild(ctx, database)
	if err != nil {
		return false, err
	}
	defer release()
	started := time.Now()

	claims, _, skipped, err := GraphAndAuthorityClaims(ctx, database, view)
	if err != nil {
		return false, err
	}
	authoritySortEdges(claims)

	excluded, err := authorityExcludedIDs(ctx, database, claims)
	if err != nil {
		return false, err
	}
	entries := len(claims) + len(excluded)
	approxBytes := int64(len(claims))*authorityBytesPerClaim + int64(len(excluded))*authorityBytesPerExcluded
	p.mu.Lock()
	old := p.built[database]
	var oldEntries int
	var oldBytes int64
	if old != nil {
		oldEntries, oldBytes = old.entries, old.approxBytes
	}
	p.mu.Unlock()
	if entries > maxEntries-oldEntries || approxBytes > maxBytes-oldBytes {
		p.log.Warn("palace authority projection rebuild refused", "module", "palace",
			"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
			"gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
			"entries", entries, "approx_bytes", approxBytes, "outcome", "refused",
			"cause", CauseProjectionBoundExceeded)
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return false, projectionUnavailable("The Palace authority projection exceeds its retention bound.", CauseProjectionBoundExceeded)
	}
	budget := &forkBudget{entries: maxEntries - oldEntries - entries, bytes: maxBytes - oldBytes - approxBytes}
	forkHeads, forkCycles, err := projectSupersessionForks(ctx, claims, budget)
	if err != nil {
		p.noteForkFailure(ctx, database, generation, err)
		return false, err
	}
	entries += budget.retainedEntries
	approxBytes += budget.retainedBytes
	writeForks := AuthorityWriteForkFindings(claims)
	collapse, cause := authorityCollapseOutcome(claims)

	built := &authorityBuilt{
		generation: generation, state: ProjectionReady, claims: claims, excluded: excluded,
		forkHeads: forkHeads, writeForks: writeForks, collapse: collapse, collapseCause: cause,
		skippedRows: skipped, forkCycles: forkCycles, entries: entries, approxBytes: approxBytes, builtAt: time.Now().UTC(),
		rebuildMillis: time.Since(started).Milliseconds(),
	}
	if consume != nil {
		if err := consume(built); err != nil {
			return false, err
		}
		p.mu.Lock()
		gate := p.gates[database]
		valid := gate != nil && !gate.discarded
		err := ctx.Err()
		p.mu.Unlock()
		if err != nil {
			return false, err
		}
		if !valid {
			return false, authorityRebuildStale()
		}
		return false, nil
	}
	current := generation
	if p.source != nil {
		current, err = p.source.CurrentGeneration(ctx, database)
		if err != nil {
			return false, err
		}
	}
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return false, err
	}
	gate := p.gates[database]
	if gate == nil || gate.discarded {
		p.mu.Unlock()
		return false, authorityRebuildStale()
	}
	old = p.built[database]
	publish := current == generation && (old == nil || old.generation.Sequence < generation.Sequence || old.generation == generation)
	if publish {
		p.built[database] = built
	}
	p.mu.Unlock()

	p.log.Debug("palace authority projection rebuilt", "module", "palace",
		"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
		"gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision, "claims", len(claims), "excluded", len(excluded),
		"forks", len(forkHeads), "fork_cycles", forkCycles, "write_forks", len(writeForks), "collapse", collapse,
		"skipped_rows", skipped, "entries", entries, "approx_bytes", approxBytes,
		"state", string(ProjectionReady), "published", publish, "dur_ms", built.rebuildMillis, "outcome", "ok")
	return publish, nil
}
