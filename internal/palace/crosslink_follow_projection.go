package palace

// crosslink_follow_projection.go — crosslink's SetProjection: the cross-database
// read path follow answers from (contracts/catalog/palace-port-manifest.v1.md
// row 301, split from crosslink_query.go at a type boundary for CLAUDE.md's
// 300-line bound; that file's header governs this one).
//
// W-native; no quarry provenance. The quarry has no projection seam at all: its
// cross-edge reads happen inline under the DBManager lock, so there is nothing
// here to port.
//
// palace-crosslink.v1.md "Query, follow and face" opens with the rule this file
// exists for: "Crosslink is one of the two set-scoped projections, so its
// cross-database read path implements `SetProjection` (ruling 3): `RebuildSet`
// over the caller's ViewSet and `StampSet` reporting every Generation in it, with
// `ProjectionFootprint.BuiltSet` naming that set."
//
// What it retains is the load-bearing part, so it is stated exactly. It keeps the
// cross ROWS (bounded by the crosslink capacity bound of 100,000) and one
// endpoint FACT — node identity, bounded subject, updated-at, archived, missing —
// per endpoint that falls inside the built scope. It keeps no memory body, no
// vector, no keyword, no metadata and no View: every projection rule in
// projection.go holds. It never writes, never persists a conclusion, never calls
// another projection's Rebuild, and holds its own lock only to publish.
//
// Freshness has TWO inputs here, which is why this projection cannot reuse
// citations' check unchanged: a member Generation can be current while a
// crosslink write has advanced the crosslink revision, because a crosslink write
// deliberately touches no per-database snapshot and moves no Generation digest
// (rulings 6, 21, 43). fresh() therefore compares both, and a change in either is
// a rebuild, never a stale-as-ready.

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const crosslinkProjectionName = "crosslink"

// crosslinkEndpointKey addresses one endpoint inside the built scope.
type crosslinkEndpointKey struct {
	database string
	id       int64
}

// crosslinkEndpointFact is everything the projection retains about one resolved
// endpoint: a bounded summary, never a body. missing is the read fact — the
// endpoint's database WAS read at the built Generation and the memory is not in
// it — which is a dangling crosslink and not an absent answer.
type crosslinkEndpointFact struct {
	subject   string
	updatedAt string
	archived  bool
	missing   bool
}

// crosslinkFollowBuild is one published cross-database conclusion: the rows, the
// endpoint facts for the scope they were resolved against, and the crosslink
// revision the rows were read at.
type crosslinkFollowBuild struct {
	revision  uint64
	rows      []CrossDBEdge
	endpoints map[crosslinkEndpointKey]crosslinkEndpointFact
}

type crosslinkRequestView struct {
	build       crosslinkFollowBuild
	generations []Generation
	scope       []string
}

// crosslinkFollowProjection is the SetProjection. Like citations it holds at most
// one built result, for the scope it was last built against; a scope change
// replaces the cached build rather than keeping one per scope.
type crosslinkFollowProjection struct {
	source ProjectionSource
	rows   CrosslinkRowSource
	log    *slog.Logger

	mu            sync.RWMutex
	scope         []string
	generations   []Generation
	state         ProjectionState
	built         crosslinkFollowBuild
	builtAt       time.Time
	rebuildMillis int64
}

var _ SetProjection = (*crosslinkFollowProjection)(nil)

func newCrosslinkFollowProjection(source ProjectionSource, rows CrosslinkRowSource, log *slog.Logger) *crosslinkFollowProjection {
	return &crosslinkFollowProjection{source: source, rows: rows, log: log, state: ProjectionEmpty}
}

func (p *crosslinkFollowProjection) ProjectionName() string { return crosslinkProjectionName }

// RebuildSet reads the ViewSet the caller already acquired, resolves every
// endpoint whose database is in that set, and publishes the result stamped with
// every member Generation and with the crosslink revision the rows were read at.
//
// An endpoint outside the set is NOT resolved and NOT recorded: "the caller did
// not name this database" is a different fact from "the memory is not there", and
// recording an absence here would let follow report the first as the second.
func (p *crosslinkFollowProjection) RebuildSet(ctx context.Context, views ViewSet) error {
	_, err := p.buildSet(ctx, views)
	return err
}

func (p *crosslinkFollowProjection) buildSet(ctx context.Context, views ViewSet) (crosslinkRequestView, error) {
	started := time.Now()
	scope := views.Databases()
	rows, revision, err := p.rows.CrosslinkRows(ctx)
	if err != nil {
		p.diagnostic("warn", scope, nil, 0, started, "unavailable", errorCause(err))
		return crosslinkRequestView{}, err
	}
	endpoints := make(map[crosslinkEndpointKey]crosslinkEndpointFact)
	for _, row := range rows {
		if err := memoryContext(ctx); err != nil {
			return crosslinkRequestView{}, err
		}
		p.resolveEndpoint(views, endpoints, crosslinkEndpointKey{row.SourceDB, row.SourceID})
		p.resolveEndpoint(views, endpoints, crosslinkEndpointKey{row.TargetDB, row.TargetID})
	}
	generations := views.Generations()

	entries := len(rows) + len(endpoints)
	approxBytes := crosslinkFootprintBytes(rows, endpoints)
	if entries > ProjectionMaxEntries || approxBytes > ProjectionMaxRetainedBytes {
		p.diagnostic("warn", scope, generations, revision, started, "refused", CauseProjectionBoundExceeded,
			"entries", entries, "approx_bytes", approxBytes)
		return crosslinkRequestView{}, projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryExplicitPolicyOnly,
			"The Palace crosslink projection would exceed its retention bound.", CauseProjectionBoundExceeded)
	}

	p.mu.Lock()
	p.scope = append([]string(nil), scope...)
	p.generations = generations
	p.state = ProjectionReady
	p.built = crosslinkFollowBuild{revision: revision, rows: rows, endpoints: endpoints}
	p.builtAt = started
	p.rebuildMillis = time.Since(started).Milliseconds()
	p.mu.Unlock()

	p.diagnostic("info", scope, generations, revision, started, "ok", "",
		"rows", len(rows), "endpoints", len(endpoints), "entries", entries, "approx_bytes", approxBytes)
	return crosslinkRequestView{build: crosslinkFollowBuild{revision: revision, rows: rows, endpoints: endpoints}, generations: append([]Generation(nil), generations...), scope: append([]string(nil), scope...)}, nil
}

// resolveEndpoint records one endpoint fact when its database is in the set. The
// View's Memory read borrows the snapshot's record and bumps no access tracking;
// the subject is copied and bounded before the View is released, so nothing is
// retained past the Generation.
func (p *crosslinkFollowProjection) resolveEndpoint(views ViewSet,
	into map[crosslinkEndpointKey]crosslinkEndpointFact, key crosslinkEndpointKey,
) {
	if _, done := into[key]; done {
		return
	}
	view, ok := views.View(key.database)
	if !ok || view == nil {
		return
	}
	memory, present := view.Memory(key.id)
	if !present {
		into[key] = crosslinkEndpointFact{missing: true}
		return
	}
	into[key] = crosslinkEndpointFact{
		subject:   truncateGraphContextStr(crosslinkEndpointSubject(memory), crosslinkSubjectBound),
		updatedAt: memory.UpdatedAt.UTC().Format(time.RFC3339Nano),
		archived:  memory.IsArchived,
	}
}

// crosslinkEndpointSubject prefers the stored subject and falls back to the
// content only because a subjectless memory would otherwise render as an empty
// endpoint; the result is bounded by the caller either way and is a summary, not
// a body.
func crosslinkEndpointSubject(memory Memory) string {
	if memory.Subject != "" {
		return memory.Subject
	}
	return memory.Content
}

// StampSet reports the built Generation set and one state, because a
// cross-database conclusion is only as fresh as its stalest member.
func (p *crosslinkFollowProjection) StampSet() ([]Generation, ProjectionState) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]Generation(nil), p.generations...), p.state
}

// Footprint reports this projection's own accounting, with BuiltSet naming the
// whole Generation set it built from — ruling 3.
func (p *crosslinkFollowProjection) Footprint() ProjectionFootprint {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return ProjectionFootprint{
		ProjectionName: crosslinkProjectionName,
		BuiltSet:       append([]Generation(nil), p.generations...),
		State:          p.state,
		Entries:        len(p.built.rows) + len(p.built.endpoints),
		ApproxBytes:    int64(crosslinkFootprintBytes(p.built.rows, p.built.endpoints)),
		BuiltAt:        p.builtAt.UTC().Format(time.RFC3339Nano),
		RebuildMillis:  p.rebuildMillis,
	}
}

// Discard drops the whole cached set. A set-scoped projection has no single
// database to discard on its own.
func (p *crosslinkFollowProjection) Discard() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scope, p.generations, p.state = nil, nil, ProjectionEmpty
	p.built = crosslinkFollowBuild{}
	p.builtAt, p.rebuildMillis = time.Time{}, 0
}
