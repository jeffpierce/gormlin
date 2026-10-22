// ported from gormlin-app internal/palace/authority_stage.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Projection half of the quarry's authority stage (port manifest, section 4,
// row "authority_stage.go -> authority_projection.go"). The post-gate stage half
// is authority_stage.go plus authority_stage_collapse.go; all three carry this
// same header, as the manifest's split rule requires for one quarry file.
//
// seam adaptation: Engine.authorityClaims (a read lock over e.outEdges with
// classAwareEdgeDedupKey deduplication) becomes claim adaptation over a View,
// through GraphAndAuthorityClaims (recall_graph_stage_claims.go), which
// View.EachEdge already yields once per logical row in deterministic order — so
// the manual dedup is dropped as redundant rather than reimplemented, and the
// quarry's authorityClaimFromEdge is replaced by LiftStoredEdge, the crosslink
// owner's one identity bridge (ruling 41). Added around it: the
// palace-projection-seam.v1.md Projection interface
// (ProjectionName/Stamp/Rebuild/Discard/Footprint), with Stamp returning
// BuiltUnder (ruling 4) — a cohort or config change is a discard, never a
// stale-as-ready. The node-id mapping is kept both ways, as the manifest row
// requires.
//
// divergences:
//   - R1 this projection is Digest-keyed, not GraphRevision-keyed: it reads memory
//     archive state as well as edge rows
//     (palace-authority-maintenance.v1.md, "The projection reads memory archive
//     state as well as edge rows, so it keys freshness on Digest").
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
// database is the NodeRef namespace, which is ruling 54 and no longer a
// divergence: "Authority node identity is `<database>/memory/<decimal id>`",
// amending palace-authority-maintenance.v1.md:49-51, because the quarry join,
// the crosslink lift, the recall stage and the citations MemoryRef all carry the
// database and the contract line was the outlier. Ruling 54 also says to "remove
// the R41/R35 divergence notes from `authority_projection.go` /
// `authority_stage.go` headers once amended"; the notes are gone from the
// divergences list above, and this sentence — which still pointed at one of them
// — is corrected here (phase 2f) rather than left dangling.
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
	if view == nil {
		return projectionUnavailable("The Palace authority projection has no view to rebuild from.", CauseProjectionUnavailable)
	}
	database, generation := view.Database(), view.Generation()
	started := time.Now()

	claims, _, skipped, err := GraphAndAuthorityClaims(ctx, database, view)
	if err != nil {
		return err
	}
	authoritySortEdges(claims)

	excluded, err := authorityExcludedIDs(ctx, database, claims)
	if err != nil {
		return err
	}
	forkHeads := PresentSupersessionForkHeads(claims)
	writeForks := AuthorityWriteForkFindings(claims)
	collapse, cause := authorityCollapseOutcome(claims)

	entries := len(claims) + len(excluded)
	approxBytes := int64(len(claims))*authorityBytesPerClaim + int64(len(excluded))*authorityBytesPerExcluded
	if entries > ProjectionMaxEntries || approxBytes > ProjectionMaxRetainedBytes {
		p.log.Warn("palace authority projection rebuild refused", "module", "palace",
			"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
			"gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
			"entries", entries, "approx_bytes", approxBytes, "outcome", "refused",
			"cause", CauseProjectionBoundExceeded)
		p.markUnavailable(database, generation)
		return projectionUnavailable("The Palace authority projection exceeds its retention bound.",
			CauseProjectionBoundExceeded)
	}

	built := &authorityBuilt{
		generation: generation, state: ProjectionReady, claims: claims, excluded: excluded,
		forkHeads: forkHeads, writeForks: writeForks, collapse: collapse, collapseCause: cause,
		skippedRows: skipped, entries: entries, approxBytes: approxBytes, builtAt: time.Now().UTC(),
		rebuildMillis: time.Since(started).Milliseconds(),
	}
	p.mu.Lock()
	p.built[database] = built
	p.mu.Unlock()

	p.log.Debug("palace authority projection rebuilt", "module", "palace",
		"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
		"gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision, "claims", len(claims), "excluded", len(excluded),
		"forks", len(forkHeads), "write_forks", len(writeForks), "collapse", collapse,
		"skipped_rows", skipped, "entries", entries, "approx_bytes", approxBytes,
		"state", string(ProjectionReady), "dur_ms", built.rebuildMillis, "outcome", "ok")
	return nil
}

// markUnavailable records that this database cannot answer. It is never an empty
// ready state: nothing may conclude "no claims" from a rebuild that refused.
func (p *AuthorityProjection) markUnavailable(database string, generation Generation) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.built[database] = &authorityBuilt{generation: generation, state: ProjectionUnavailable, builtAt: time.Now().UTC()}
}

// markStale downgrades a Ready state after the caller has compared the built
// stamp against CurrentGeneration — the seam's pull-based freshness check,
// performed at most once per served read and never in a loop.
func (p *AuthorityProjection) markStale(database string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if built := p.built[database]; built != nil && built.state == ProjectionReady {
		built.state = ProjectionStale
	}
}

// read serves one database's built state. ok is false when it was never built.
func (p *AuthorityProjection) read(database string) (authorityBuilt, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	built := p.built[database]
	if built == nil {
		return authorityBuilt{state: ProjectionEmpty}, false
	}
	snapshot := *built
	snapshot.claims = authorityCloneEdges(built.claims)
	snapshot.excluded = make(map[int64]struct{}, len(built.excluded))
	for id := range built.excluded {
		snapshot.excluded[id] = struct{}{}
	}
	return snapshot, true
}
