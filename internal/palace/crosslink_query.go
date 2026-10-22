package palace

// crosslink_query.go — gormlin.palace.crosslink.query.v1: the crosslink read
// surface's row-only half, plus the service both read actions dispatch through
// (contracts/catalog/palace-port-manifest.v1.md row 301, owns_bytes no).
//
// W-native; no quarry provenance. Reference only:
// internal/palace/dbmanager_cross.go (ListCrossDBEdges) and
// internal/palace/crosslink.go @ db473fe6225d9a91db429be4e9971df576db17d7.
// Nothing is lifted. The quarry answers one flat row list with no page order, no
// endpoint resolution, no Generation set and no revision, and it reads
// dm.meta.CrossEdges directly under the manager's lock; this surface reads a
// detached copy through CrosslinkRowSource and never touches a snapshot on this
// action at all.
//
// Split for CLAUDE.md's 300-line bound, every part under this header:
// crosslink_follow.go carries gormlin.palace.crosslink.follow.v1 and the endpoint
// shaping, and crosslink_follow_projection.go carries the SetProjection that
// follow reads (ruling 3). This file carries the service, the query action, the
// shared validation and the shared wire helpers.
//
// The rules this file implements, from palace-crosslink.v1.md "Query, follow and
// face":
//
//   - "Crosslink query takes an explicit catalogued database and positive
//     memory_id and returns rows where that database and ID are source or
//     target" — catalogued is proved through ProjectionSource.DatabaseNames,
//     which loads no snapshot and acquires nothing (ruling 2), because a query
//     for stored cross ROWS reads no memory and must not be able to conclude
//     anything about one.
//   - "offset non-negative, limit default 25 and bounded to 100, ordered by
//     source database, source ID, target database, target ID, relation type,
//     class and creation time" — the order is crosslinkRowLess in
//     crosslink_store.go, applied once at the byte owner so both actions page the
//     same sequence.
//   - "Tool output is bounded typed data marked untrusted_data with exact
//     database and revision provenance" — every reply carries the crosslink
//     revision it was computed at and sets UntrustedData.
//
// Query resolves no endpoint: both endpoints report Resolved false with their
// canonical node identity and nothing else. That is not a degraded answer, it is
// the action's scope — resolving a foreign endpoint means reading another
// database, which only follow's explicitly named ViewSet authorizes (r52).

import (
	"context"
	"log/slog"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	crosslinkDefaultLimit = 25
	crosslinkMaxLimit     = 100
	// crosslinkSubjectBound is how much of an endpoint's subject a bounded
	// summary carries. It is a summary field, never a memory body.
	crosslinkSubjectBound = 120
)

// crosslinkService is the seam.PalaceCrosslinkQueryService implementation. It
// holds a ProjectionSource for the catalog vocabulary and the ViewSets follow
// needs, and a CrosslinkRowSource for the stored rows. It holds no *Store, no
// View and no Generation.
type crosslinkService struct {
	source     ProjectionSource
	rows       CrosslinkRowSource
	projection *crosslinkFollowProjection
	log        *slog.Logger
}

var _ seam.PalaceCrosslinkQueryService = (*crosslinkService)(nil)

// NewCrosslinkService returns the crosslink read surface over source (the
// projection seam) and rows (the crosslink byte owner). Both are normally the
// same *Store; they are separate parameters because they are separate
// authorities, and the reader must not be able to reach one through the other.
// log may be nil, in which case diagnostics are silently dropped.
func NewCrosslinkService(source ProjectionSource, rows CrosslinkRowSource, log *slog.Logger) seam.PalaceCrosslinkQueryService {
	return &crosslinkService{source: source, rows: rows,
		projection: newCrosslinkFollowProjection(source, rows, log), log: log}
}

// QueryCrosslinks lists the stored cross rows incident to one explicit memory in
// one explicit catalogued database. It reads no snapshot, resolves no endpoint
// and bumps no access tracking.
func (s *crosslinkService) QueryCrosslinks(ctx context.Context, in seam.PalaceCrosslinkQuery) (seam.PalaceCrosslinkPage, error) {
	started := time.Now()
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceCrosslinkPage{}, err
	}
	limit, err := crosslinkPageLimit(in.Limit, in.Offset)
	if err != nil {
		s.readDiagnostic("crosslink_query", in.Database, in.MemoryID, nil, 0, 0, 0, started, err)
		return seam.PalaceCrosslinkPage{}, err
	}
	if err := s.requireCataloguedEndpoint(ctx, in.Database, in.MemoryID); err != nil {
		s.readDiagnostic("crosslink_query", in.Database, in.MemoryID, nil, 0, 0, 0, started, err)
		return seam.PalaceCrosslinkPage{}, err
	}
	rows, revision, err := s.rows.CrosslinkRows(ctx)
	if err != nil {
		s.readDiagnostic("crosslink_query", in.Database, in.MemoryID, nil, revision, 0, 0, started, err)
		return seam.PalaceCrosslinkPage{}, err
	}
	matched := crosslinkIncidentRows(rows, in.Database, in.MemoryID)
	matched, hidden := crosslinkVisibleRows(ctx, matched)
	page := crosslinkPage(matched, in.Offset, limit)
	wire := make([]seam.PalaceCrosslinkRow, 0, len(page))
	for _, row := range page {
		wire = append(wire, s.crosslinkRowWire(row,
			crosslinkUnresolvedEndpoint(row.SourceDB, row.SourceID),
			crosslinkUnresolvedEndpoint(row.TargetDB, row.TargetID)))
	}
	s.readDiagnostic("crosslink_query", in.Database, in.MemoryID, nil, revision, len(matched), hidden, started, nil)
	return seam.PalaceCrosslinkPage{
		Database: in.Database, MemoryID: in.MemoryID, CrosslinkRevision: revision,
		Rows: wire, Total: len(matched), Offset: in.Offset, Limit: limit,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), UntrustedData: true,
	}, nil
}

// requireCataloguedEndpoint refuses a blank, malformed or uncatalogued database
// and a non-positive memory id. An uncatalogued name is ERR-ROUTE-UNAVAILABLE
// with the seam's projection_unavailable cause, never an empty page: nothing may
// conclude "no crosslinks" from a database that does not exist.
func (s *crosslinkService) requireCataloguedEndpoint(ctx context.Context, database string, memoryID int64) error {
	if !crosslinkQueryNameOK(database) || memoryID < 1 {
		return crosslinkRefused("The Palace crosslink query is invalid.", "crosslink_query_invalid")
	}
	names, err := s.source.DatabaseNames(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if name == database {
			return nil
		}
	}
	return projectionUnavailable("The named Palace database is not catalogued.", CauseProjectionUnavailable)
}

func crosslinkQueryNameOK(database string) bool {
	return database != "" && validName(database) && utf8.ValidString(database) &&
		len([]byte(database)) <= maxInstructionDatabase
}

// crosslinkPageLimit applies the default and the bound. A limit past the bound
// REFUSES rather than being clamped, so a caller never reads a short page as a
// complete one, and a negative offset or limit is invalid.
func crosslinkPageLimit(limit, offset int) (int, error) {
	if offset < 0 || limit < 0 {
		return 0, crosslinkRefused("The Palace crosslink page request is invalid.", "crosslink_page_invalid")
	}
	if limit == 0 {
		return crosslinkDefaultLimit, nil
	}
	if limit > crosslinkMaxLimit {
		return 0, crosslinkRefused("The Palace crosslink query limit is too large.", "crosslink_limit_bound")
	}
	return limit, nil
}

// crosslinkIncidentRows selects the rows where database/memoryID is the source or
// the target endpoint. Input order is already the contract's total order, so the
// selection preserves it and no second sort can disagree with the first.
func crosslinkIncidentRows(rows []CrossDBEdge, database string, memoryID int64) []CrossDBEdge {
	out := make([]CrossDBEdge, 0, len(rows))
	for _, row := range rows {
		if (row.SourceDB == database && row.SourceID == memoryID) ||
			(row.TargetDB == database && row.TargetID == memoryID) {
			out = append(out, row)
		}
	}
	return out
}

// crosslinkPage slices one page out of an ordered selection. An offset past the
// end yields an empty page with the exact total, never an error.
func crosslinkPage(rows []CrossDBEdge, offset, limit int) []CrossDBEdge {
	start := offset
	if start > len(rows) {
		start = len(rows)
	}
	end := start + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

// crosslinkNodeIdentity renders a node the ONE way every Palace surface names
// one: `<database>/memory/<decimal id>` — prime's phase-2c ruling 54. It is built
// through NewNodeRef (ruling 41's type, imported, never redeclared) so a database
// name carrying the reserved separator cannot silently produce an ambiguous
// identity; a name that cannot form a NodeRef renders empty rather than a
// half-formed string, and the endpoint's database and id fields still carry the
// exact stored values.
func crosslinkNodeIdentity(database string, id int64) string {
	ref, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(id, 10))
	if err != nil {
		return ""
	}
	return ref.String()
}

// crosslinkUnresolvedEndpoint is an endpoint no snapshot was read for: the query
// action's answer for both ends, and follow's answer for an end whose database
// the caller did not name.
func crosslinkUnresolvedEndpoint(database string, id int64) seam.PalaceCrosslinkEndpoint {
	return seam.PalaceCrosslinkEndpoint{Database: database, MemoryID: id,
		Node: crosslinkNodeIdentity(database, id), Resolved: false}
}

// crosslinkRowWire renders one stored row with the endpoints the caller's action
// resolved. Strength is the exact stored number; Confidence is the type seam's
// lifted value, and StoredStrength appears only when the lift clamped a stored
// strength above 1 to confidence 1 (ruling 22), so the original number stays
// recoverable without re-reading storage. The class travels as both its stored
// number and its name, because the enum is open at storage.
func (s *crosslinkService) crosslinkRowWire(row CrossDBEdge, source, target seam.PalaceCrosslinkEndpoint) seam.PalaceCrosslinkRow {
	confidence, clamped := liftConfidenceFromStrength(row.Strength)
	out := seam.PalaceCrosslinkRow{
		ID: row.ID, Source: source, Target: target,
		RelationType: row.RelationType, Class: int(row.Class), ClassName: graphClassName(row.Class),
		Strength: row.Strength, Confidence: confidence,
		CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano), CreatedBy: row.CreatedBy,
		Bidirectional: row.Bidirectional,
		AuthoredBy:    writtenByFor(s.source, row.AuthoredBy),
	}
	if clamped {
		stored := row.Strength
		out.StoredStrength = &stored
	}
	return out
}

// crosslinkRefused is this surface's ERR-PROTOCOL-UNQUALIFIED: an invalid
// request, with the exact cause a log can be grepped for.
func crosslinkRefused(message, cause string) error {
	return graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, cause)
}

// readDiagnostic is the palace.crosslink module's crosslink_query and
// crosslink_follow operations, traceable through `gormlin --debug=palace.crosslink`
// or the family through `--debug=palace`. Memory subjects, content, keywords,
// vectors and metadata never appear, and the ids are operation-scoped fields
// rather than metric labels.
func (s *crosslinkService) readDiagnostic(operation, database string, memoryID int64, scope []string,
	revision uint64, total, visibilityFiltered int, started time.Time, err error,
) {
	if s == nil || s.log == nil {
		return
	}
	outcome, cause := "ok", ""
	if err != nil {
		outcome, cause = "refused", errorCause(err)
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", operation,
		"database", database, "memory_id", memoryID, "scope", scope,
		"crosslink_revision", revision, "total", total, "visibility_filtered", visibilityFiltered,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	if err != nil {
		s.log.Warn("palace crosslink read", args...)
		return
	}
	s.log.Info("palace crosslink read", args...)
}
