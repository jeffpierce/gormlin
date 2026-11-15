package palace

// citation_service.go — the seam.PalaceCitationsService adapter: query
// dispatch and the four actions (forward, backlinks, stats, drift) that read
// a citationProjection built fresh (or reused) by ensureCurrent, and shape its
// state into internal/seam wire types. No provenance header: Gormlin-native, split
// from citation_projection.go at this function boundary for the
// 300-line file limit.
//
// include_archived filters on the SOURCE's archive state, applied only where
// the earlier implementation applied it (visibleLocked): a backlinks
// posting's source may be archived and is hidden by default. forward names
// one specific, already-identified source memory, so its own archive state
// does not hide its postings — the caller is asking about that memory, not
// discovering it through a filtered listing.

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	citationDefaultLimit = 50
	citationMaxLimit     = 100
)

// NewCitationsService returns a seam.PalaceCitationsService reading from
// source. log may be nil, in which case diagnostics are silently dropped.
func NewCitationsService(source ProjectionSource, log *slog.Logger) seam.PalaceCitationsService {
	return &citationServiceImpl{projection: newCitationProjection(source, log), log: log}
}

type citationServiceImpl struct {
	projection *citationProjection
	log        *slog.Logger
}

var _ seam.PalaceCitationsService = (*citationServiceImpl)(nil)

func (s *citationServiceImpl) QueryCitations(ctx context.Context, in seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	started := time.Now()
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	scope, err := citationValidateScope(in.Databases)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = citationDefaultLimit
	}
	if limit < 0 || limit > citationMaxLimit {
		return seam.PalaceCitationsReply{}, projectionRefused("The Palace citation query limit is out of range.", "citation_limit_invalid")
	}

	var reply seam.PalaceCitationsReply
	switch in.Action {
	case "forward":
		reply, err = s.forward(ctx, in, scope, limit)
	case "backlinks":
		reply, err = s.backlinks(ctx, in, scope, limit)
	case "stats":
		reply, err = s.stats(ctx, scope)
	case "drift":
		reply, err = s.drift(ctx, scope)
	default:
		err = projectionRefused("The Palace citation action is unknown.", "citation_action_unknown")
	}
	if err == nil {
		err = ctx.Err()
	}
	s.readDiagnostic(in.Action, scope, started, err)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	return reply, nil
}

func (s *citationServiceImpl) forward(ctx context.Context, in seam.PalaceCitationsQuery, scope []string, limit int) (seam.PalaceCitationsReply, error) {
	if in.Database == "" || !inScope(scope, in.Database) || in.MemoryID < 1 {
		return seam.PalaceCitationsReply{}, projectionRefused("The Palace citation forward query is invalid.", "citation_query_invalid")
	}
	view, err := s.projection.ensureCurrent(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer view.release()
	result, generations, builtScope := view.result, view.generations, view.scope
	src := MemoryRef{Database: in.Database, ID: in.MemoryID}
	temp := s.projection.newCitationLease()
	defer temp.release()
	if err := reserveCitationQueryRefs(ctx, temp, result.index, src, true); err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	targets := result.index.Forward(src)
	page := targets
	if limit > 0 && limit < len(page) {
		page = page[:limit]
	}
	postings := make([]seam.PalaceCitationsPosting, 0, len(page))
	for _, target := range page {
		postings = append(postings, wirePosting(src, target, result.resolved[CitationPosting{Source: src, Target: target}], inScope(builtScope, target.Database)))
	}
	return s.reply("forward", builtScope, generations, func(r *seam.PalaceCitationsReply) {
		r.Forward = postings
		r.VisibleTotal = len(targets)
	}), nil
}

func (s *citationServiceImpl) backlinks(ctx context.Context, in seam.PalaceCitationsQuery, scope []string, limit int) (seam.PalaceCitationsReply, error) {
	if in.Database == "" || !validName(in.Database) || in.MemoryID < 1 {
		return seam.PalaceCitationsReply{}, projectionRefused("The Palace citation backlinks query is invalid.", "citation_query_invalid")
	}
	view, err := s.projection.ensureCurrent(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer view.release()
	result, generations, builtScope := view.result, view.generations, view.scope
	target := MemoryRef{Database: in.Database, ID: in.MemoryID}
	opts := CitationQueryOptions{IncludeArchived: in.IncludeArchived, Limit: limit}
	temp := s.projection.newCitationLease()
	defer temp.release()
	if err := reserveCitationQueryRefs(ctx, temp, result.index, target, false); err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	sources := result.index.Backlinks(target, opts)
	total := result.index.BacklinkCount(target, CitationQueryOptions{IncludeArchived: in.IncludeArchived})
	postings := make([]seam.PalaceCitationsPosting, 0, len(sources))
	for _, source := range sources {
		postings = append(postings, wirePosting(source, target, result.resolved[CitationPosting{Source: source, Target: target}], inScope(builtScope, target.Database)))
	}
	return s.reply("backlinks", builtScope, generations, func(r *seam.PalaceCitationsReply) {
		r.Backlinks = postings
		r.VisibleTotal = total
	}), nil
}

func (s *citationServiceImpl) stats(ctx context.Context, scope []string) (seam.PalaceCitationsReply, error) {
	view, err := s.projection.ensureCurrent(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer view.release()
	result, generations, builtScope := view.result, view.generations, view.scope
	wire := seam.PalaceCitationsStats{
		Sources: result.stats.Sources, Targets: result.stats.Targets, Postings: result.stats.Postings,
		CrossDB: result.stats.CrossDB, Dangling: result.stats.Dangling, OutOfScope: result.stats.OutOfScope,
		SelfRefsSkipped: result.stats.SelfRefsSkipped, ArchivedSources: result.stats.ArchivedSources,
		Quarantined: string(result.stats.Quarantined),
	}
	return s.reply("stats", builtScope, generations, func(r *seam.PalaceCitationsReply) {
		r.Stats = &wire
	}), nil
}

func (s *citationServiceImpl) drift(ctx context.Context, scope []string) (seam.PalaceCitationsReply, error) {
	view, err := s.projection.ensureCurrent(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer view.release()
	result, generations, builtScope := view.result, view.generations, view.scope
	temp := s.projection.newCitationLease()
	defer temp.release()
	for _, drift := range result.perDB {
		if err := temp.reserveScaled(ctx, len(drift.Missing)+len(drift.Extra), 2, 384); err != nil {
			return seam.PalaceCitationsReply{}, err
		}
	}
	drifts := make([]seam.PalaceCitationsDrift, 0, len(result.perDB)+1)
	for _, d := range result.perDB {
		drifts = append(drifts, wireDrift(d, result.present, builtScope))
	}
	rows, ok := s.projection.source.(CrosslinkRowSource)
	var crossDrift CitationDrift
	var crosslinkRevision *uint64
	if !ok {
		crossDrift = CitationDrift{Quarantined: CitationQuarantineNotObserved, StoredUnavailable: true}
	} else {
		var revision uint64
		crossDrift, revision, err = reconcileCrossCitations(ctx, result.desiredCross, builtScope, rows, temp)
		if err != nil {
			return seam.PalaceCitationsReply{}, err
		}
		crosslinkRevision = &revision
	}
	drifts = append(drifts, wireDrift(crossDrift, result.present, builtScope))
	reply := s.reply("drift", builtScope, generations, func(r *seam.PalaceCitationsReply) {
		r.Drift = drifts
	})
	// The memory generations and crosslink revision come from separate owners;
	// this reports both observed stamps without claiming a cross-store atomic write.
	reply.CrosslinkRevision = crosslinkRevision
	return reply, nil
}

func (s *citationServiceImpl) reply(action string, scope []string, generations []Generation, fill func(*seam.PalaceCitationsReply)) seam.PalaceCitationsReply {
	r := seam.PalaceCitationsReply{Action: action, Scope: append([]string(nil), scope...), Freshness: string(FreshnessStamped)}
	r.Generations = make([]seam.PalaceCitationsGeneration, 0, len(generations))
	for _, g := range generations {
		r.Generations = append(r.Generations, seam.PalaceCitationsGeneration{Database: g.Database, Sequence: g.Sequence, Digest: g.Digest})
	}
	fill(&r)
	return r
}

func citationValidateScope(databases []string) ([]string, error) {
	if len(databases) == 0 {
		return nil, projectionRefused("A Palace citation query must name at least one database.", "citation_scope_empty")
	}
	if len(databases) > ProjectionMaxViewSetDatabases {
		return nil, projectionRefused("The Palace citation query names too many databases.", "citation_scope_bound_exceeded")
	}
	seen := make(map[string]struct{}, len(databases))
	names := make([]string, 0, len(databases))
	for _, db := range databases {
		if db == "" || !validName(db) {
			return nil, projectionRefused("A Palace citation query names an invalid database.", "citation_scope_invalid")
		}
		if _, dup := seen[db]; dup {
			return nil, projectionRefused("A Palace citation query names one database twice.", "citation_scope_duplicate")
		}
		seen[db] = struct{}{}
		names = append(names, db)
	}
	sort.Strings(names)
	return names, nil
}

func inScope(scope []string, database string) bool {
	for _, name := range scope {
		if name == database {
			return true
		}
	}
	return false
}

func wireRef(ref MemoryRef) seam.PalaceCitationsRef {
	return seam.PalaceCitationsRef{Database: ref.Database, ID: ref.ID}
}

func wirePosting(source, target MemoryRef, resolved, targetInScope bool) seam.PalaceCitationsPosting {
	resolution := "out_of_scope"
	if targetInScope {
		resolution = "dangling"
		if resolved {
			resolution = "resolved"
		}
	}
	return seam.PalaceCitationsPosting{Source: wireRef(source), Target: wireRef(target), Resolved: resolved, Resolution: resolution}
}

func wireDrift(d CitationDrift, present map[MemoryRef]struct{}, scope []string) seam.PalaceCitationsDrift {
	missing := make([]seam.PalaceCitationsPosting, 0, len(d.Missing))
	for _, p := range d.Missing {
		_, exists := present[p.Target]
		missing = append(missing, wirePosting(p.Source, p.Target, exists, inScope(scope, p.Target.Database)))
	}
	extra := make([]seam.PalaceCitationsPosting, 0, len(d.Extra))
	for _, p := range d.Extra {
		_, exists := present[p.Target]
		extra = append(extra, wirePosting(p.Source, p.Target, exists, inScope(scope, p.Target.Database)))
	}
	return seam.PalaceCitationsDrift{
		Database: d.Database, Missing: missing, Extra: extra,
		Quarantined: string(d.Quarantined), Applied: d.Applied, StoredUnavailable: d.StoredUnavailable,
	}
}

// readDiagnostic logs module palace.citations, operation projection_read.
func (s *citationServiceImpl) readDiagnostic(action string, scope []string, started time.Time, err error) {
	if s == nil || s.log == nil {
		return
	}
	outcome, cause := "ok", ""
	if err != nil {
		outcome = "refused"
		cause = errorCause(err)
	}
	args := []any{"module", string(seam.ModulePalaceCitations), "operation", "projection_read",
		"projection", citationsProjectionName, "action", action, "scope", scope,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	logOutcome(s.log, outcome, "palace citations read", args...)
}
