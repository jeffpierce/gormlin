package palace

// maintenance_audit.go — W-native. Reference only: internal/palace/engine_maintenance.go
// (AllMemories, AllEdges) and internal/agent/tools/palace/palace_maintenance.go
// (maintenanceAudit). Neither is ported: the port manifest marks this row W-native
// with the quarry as reference, because AllMemories/AllEdges are replaced by the
// View itself (contracts/catalog/palace-port-manifest.v1.md, section 4, row
// "engine_maintenance.go -> maintenance_audit.go").
//
// WHAT THE QUARRY GOT RIGHT AND THIS KEEPS. Every other full scan in the store is
// filtered, capped or ranked for a caller that wants a handful of relevant results.
// An audit wants the opposite: every row, unfiltered, so nothing with a data
// problem can hide behind a limit or an include-archived default. And an audit
// bumps NO AccessCount and NO LastAccessed — an audit must not corrupt the
// recall-frequency signal it exists to check on everyone else's behalf. W gets both
// for free from the seam: a View yields archived rows too (projection.go's
// MemoryReader) and has no access-tracking path at all.
//
// WHAT IS DIFFERENT. It is a STAMPED PROJECTION READ, not a live scan: it names the
// Generation it read, its findings are pages ordered by id exposing total and
// offset, and an unreadable database is projection_unavailable and NEVER an empty
// audit. Nothing may conclude "no findings" from a snapshot that failed to load.
//
// The quarry's cross-database prune findings, its stats duplicate of
// palace_memory_stats and its vector-threshold duplicate scan are OUT OF SCOPE
// here: stale cross rows belong to palace-crosslink.v1.md and similarity duplicate
// candidates to palace-similarity.v1.md, which this reply names as a boundary
// instead of reimplementing a threshold scan. The missing-vector count and the
// per-cohort stored-vector stats are READ FROM palace-index-coverage.v1.md rather
// than counted again, so a superseded embedding profile is visible as its own
// cohort rather than as absence and audit cannot disagree with the index view about
// one snapshot.

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maintenancePreviewRunes is the bounded rune-safe content preview length, the
// quarry's 80 unchanged. It is the only content any maintenance surface carries.
const maintenancePreviewRunes = 80

// MaintenanceService is the audit read and the repair command on one service, as
// the contract's consumer list requires: the Admin Memory Bank maintenance area,
// the palace_maintenance tool and the later loopback face all drive these two.
type MaintenanceService struct {
	store     *Store
	source    ProjectionSource
	authority *AuthorityProjection
	coverage  *IndexCoverage
	log       *slog.Logger
}

var _ seam.PalaceMaintenanceService = (*MaintenanceService)(nil)

// NewMaintenanceService returns the maintenance service over store. authority may
// be nil, in which case one is created over the same source; coverage may be nil,
// and the audit then reports coverage_unavailable rather than counting vectors
// itself, because a second count is how two surfaces start disagreeing about one
// snapshot. log may be nil.
func NewMaintenanceService(store *Store, authority *AuthorityProjection, coverage *IndexCoverage, log *slog.Logger) *MaintenanceService {
	if log == nil {
		log = slog.Default()
	}
	if authority == nil {
		authority = NewAuthorityProjection(store, log)
	}
	return &MaintenanceService{store: store, source: store, authority: authority, coverage: coverage, log: log}
}

// AuditPalace is gormlin.palace.maintenance.audit.v1: a stamped read of one
// explicitly named database at one Generation.
func (m *MaintenanceService) AuditPalace(ctx context.Context, in seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
	if m == nil || m.source == nil {
		return seam.PalaceMaintenanceAudit{}, projectionUnavailable(
			"The Palace maintenance service is unavailable.", CauseProjectionUnavailable)
	}
	if in.Database == "" {
		return seam.PalaceMaintenanceAudit{}, projectionRefused(
			"The Palace audit requires an explicitly named database.", "database_unqualified")
	}
	offset, limit, err := maintenancePage(in.Offset, in.Limit)
	if err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	started := time.Now()

	view, err := m.source.AcquireView(ctx, in.Database)
	if err != nil {
		// An absent, unreadable or catalog-mismatched database is
		// projection_unavailable and never an empty audit.
		return seam.PalaceMaintenanceAudit{}, err
	}
	defer view.Release()

	if err := m.authority.Rebuild(ctx, view); err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	built, ok := m.authority.read(in.Database)
	if !ok {
		return seam.PalaceMaintenanceAudit{}, projectionUnavailable(
			"The Palace authority projection has no state for this database.", CauseProjectionUnavailable)
	}

	generation := view.Generation()
	audit := seam.PalaceMaintenanceAudit{
		Database: in.Database, Generation: maintenanceGenerationWire(generation),
		State: string(built.state), BuiltAt: built.builtAt.UTC().Format(time.RFC3339Nano),
		Offset: offset, Limit: limit, Edges: view.EdgeCount(),
		SimilarityDuplicatesOwner: "contracts/catalog/palace-similarity.v1.md",
	}

	present, err := m.auditMemories(ctx, view, offset, limit, &audit)
	if err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	if err := m.auditEdges(ctx, view, present, offset, limit, &audit); err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	m.auditCoverage(ctx, in.Database, &audit)
	audit.Authority = maintenanceAuthorityFindings(built, offset, limit)

	m.log.Debug("palace maintenance audit", "module", "palace", "op", "maintenance_audit",
		"db", in.Database, "gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
		"total", audit.Memories, "empty_subject", audit.EmptySubjectTotal, "missing_vector", audit.MissingVector,
		"dangling_edges", audit.DanglingEdgeTotal, "unclassified_relations", audit.UnclassifiedRelationTotal,
		"fork_heads", audit.Authority.ForkHeadTotal, "collapse", audit.Authority.Collapse,
		"bundles", audit.Authority.ConflictTotal, "dur_ms", time.Since(started).Milliseconds(), "outcome", "ok")
	return audit, nil
}

// auditMemories walks every memory once — archived rows included — and returns the
// id set the edge pass needs. Iteration is ascending id, so the empty-subject page
// is ordered by id without a second sort.
func (m *MaintenanceService) auditMemories(ctx context.Context, view View, offset, limit int,
	audit *seam.PalaceMaintenanceAudit) (map[int64]struct{}, error) {
	present := make(map[int64]struct{}, view.MemoryCount())
	empties := make([]seam.PalaceMaintenanceEmptySubject, 0)
	err := view.EachMemory(ctx, func(memory Memory) bool {
		present[memory.ID] = struct{}{}
		audit.Memories++
		if memory.IsArchived {
			audit.Archived++
		}
		if memory.Foundational {
			audit.Foundational++
		}
		if memory.Subject == "" {
			empties = append(empties, seam.PalaceMaintenanceEmptySubject{
				MemoryID:       memory.ID,
				ContentPreview: maintenancePreview(memory.Content, maintenancePreviewRunes),
				CreatedAt:      authorityTimeWire(memory.CreatedAt),
			})
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	audit.EmptySubjectTotal = len(empties)
	audit.EmptySubjects = maintenancePageSlice(empties, offset, limit)
	return present, nil
}
