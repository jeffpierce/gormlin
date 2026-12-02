package palace

// citation_service.go — the seam.PalaceCitationsService adapter: query
// dispatch and shared reply shaping. Page actions stream authority views
// instead of materializing a full derived citation index for a read.
//
// include_archived filters on the SOURCE's archive state, applied only in backlinks: a backlinks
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
	return &citationServiceImpl{projection: newCitationProjection(source), log: log}
}

type citationServiceImpl struct {
	projection *citationProjection
	log        *slog.Logger
}

var _ seam.PalaceCitationsService = (*citationServiceImpl)(nil)

func (s *citationServiceImpl) QueryCitations(ctx context.Context, in seam.PalaceCitationsQuery) (result seam.PalaceCitationsReply, resultErr error) {
	started := time.Now()
	var scope []string
	defer func() { s.readDiagnostic(in.Action, scope, result, started, resultErr) }()
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, citationSourceReadKey{}, true)
	var err error
	scope, err = citationValidateScope(in.Databases)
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
	case "forward", "backlinks", "drift", "dangling":
		reply, err = s.scopePage(ctx, in, scope, limit)
	case "stats":
		if in.Cursor != "" || in.Limit != 0 {
			err = projectionRefused("Palace citation stats is a whole-scope summary, not a page.", "citation_query_invalid")
		} else {
			reply, err = s.citationStatsPage(ctx, scope)
		}
	default:
		err = projectionRefused("The Palace citation action is unknown.", "citation_action_unknown")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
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
	if len(databases) > CitationMaxScopeDatabases {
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

// readDiagnostic logs module palace.citations, operation projection_read.
func (s *citationServiceImpl) readDiagnostic(action string, scope []string, reply seam.PalaceCitationsReply, started time.Time, err error) {
	if s == nil || s.log == nil {
		return
	}
	outcome, cause := "ok", ""
	if err != nil {
		outcome = "refused"
		cause = errorCause(err)
	}
	args := []any{"module", string(seam.ModulePalaceCitations), "operation", "projection_read",
		"projection", citationsProjectionName, "action", action, "scope_size", len(scope), "scope", scope,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	rows, total := len(reply.Forward)+len(reply.Backlinks)+len(reply.Dangling), reply.VisibleTotal
	var missing, extra int
	for _, db := range reply.Drift {
		rows += len(db.Missing) + len(db.Extra)
		if db.Database != "" {
			missing += db.MissingTotal
			extra += db.ExtraTotal
		}
	}
	if reply.Stats != nil {
		rows, total = 1, reply.Stats.Postings
	}
	args = append(args, "rows", rows, "visible_total", total, "more", reply.NextCursor != "")
	if action == "drift" {
		args = append(args, "missing_total", missing, "extra_total", extra)
	}
	if reply.OutOfScope != nil {
		args = append(args, "out_of_scope", *reply.OutOfScope)
	}
	logOutcome(s.log, outcome, "palace citations read", args...)
}

// citationSourceReadKey scopes detail-level acquisition and generation logs
// to this request. Other projection consumers keep their own diagnostics.
type citationSourceReadKey struct{}

func citationSourceReadLevel(ctx context.Context) string {
	if ctx.Value(citationSourceReadKey{}) == true {
		return "debug"
	}
	return "info"
}

func (s *citationServiceImpl) readRetryDiagnostic(action string, scope []string, started time.Time, attempt int) {
	if s.log == nil {
		return
	}
	outcome, cause, effect := "retrying", "citation_inputs_changed", "read_again_with_current_views"
	if attempt == citationProjectionReadAttempts {
		outcome, cause, effect = "refused", CauseProjectionStale, "stopped_after_one_reread"
	}
	s.log.Debug("palace citations read attempt", "module", string(seam.ModulePalaceCitations),
		"operation", "projection_read", "action", action, "scope_size", len(scope),
		"duration_ms", time.Since(started).Milliseconds(), "attempt", attempt,
		"outcome", outcome, "cause", cause, "effect", effect, "receipt", true)
}
