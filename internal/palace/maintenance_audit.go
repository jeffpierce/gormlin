package palace

// maintenance_audit.go — Gormlin-native. Reference only: the earlier implementation's
// AllMemories, AllEdges and maintenanceAudit. None is ported: this file is
// Gormlin-native, because AllMemories/AllEdges are replaced by the
// View itself.
//
// WHAT THE EARLIER IMPLEMENTATION GOT RIGHT AND THIS KEEPS. Every other full scan in the store is
// filtered, capped or ranked for a caller that wants a handful of relevant results.
// An audit wants the opposite: every row, unfiltered, so nothing with a data
// problem can hide behind a limit or an include-archived default. And an audit
// bumps NO AccessCount and NO LastAccessed — an audit must not corrupt the
// recall-frequency signal it exists to check on everyone else's behalf. Gormlin gets both
// for free from the seam: a View yields archived rows too (projection.go's
// MemoryReader) and has no access-tracking path at all.
//
// WHAT IS DIFFERENT. It is a STAMPED PROJECTION READ, not a live scan: it names the
// Generation it read, its findings are pages ordered by id exposing total and
// offset, and an unreadable database is projection_unavailable and NEVER an empty
// audit. Nothing may conclude "no findings" from a snapshot that failed to load.
//
// The earlier cross-database prune findings, its stats duplicate of
// palace_memory_stats and its vector-threshold duplicate scan are OUT OF SCOPE
// here: stale cross rows belong to the crosslink projection and similarity duplicate
// candidates to the similarity projection, which this reply names as a boundary
// instead of reimplementing a threshold scan. The missing-vector count and the
// per-cohort stored-vector stats are READ FROM the index-coverage projection rather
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
// earlier implementation's 80 unchanged. It is the only content any maintenance surface carries.
const maintenancePreviewRunes = 80

const maintenanceAuditReadAttempts = 3

// MaintenanceService is the audit read and the repair command on one service, as
// the Palace maintenance tool and loopback face use.
type MaintenanceService struct {
	store       *Store
	source      ProjectionSource
	authority   *AuthorityProjection
	coverage    *IndexCoverage
	coveragePin func(context.Context) (VectorCohort, uint64, error)
	log         *slog.Logger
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
	var audit seam.PalaceMaintenanceAudit
	var err error
	for attempt := 1; attempt <= maintenanceAuditReadAttempts; attempt++ {
		audit, err = m.auditPalaceOnce(ctx, in)
		if err == nil || errorCause(err) != CauseProjectionStale || ctx.Err() != nil {
			return audit, err
		}
		if attempt < maintenanceAuditReadAttempts && m.log != nil {
			m.log.Info("palace maintenance audit re-read", "module", "palace", "op", "maintenance_audit",
				"db", in.Database, "attempt", attempt, "of", maintenanceAuditReadAttempts,
				"cause", CauseProjectionStale, "effect", "read_again_with_current_view", "receipt", true)
		}
	}
	return audit, err
}

func (m *MaintenanceService) auditPalaceOnce(ctx context.Context, in seam.PalaceMaintenanceAuditQuery) (seam.PalaceMaintenanceAudit, error) {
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

	generation := view.Generation()
	audit := seam.PalaceMaintenanceAudit{
		Database: in.Database, Generation: maintenanceGenerationWire(generation),
		Offset: offset, Limit: limit, Edges: view.EdgeCount(),
		SimilarityDuplicatesOwner: "contracts/catalog/palace-similarity.v1.md",
	}
	_, err = m.authority.rebuildHeld(ctx, view, func(built *authorityBuilt) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		audit.State = string(built.state)
		audit.BuiltAt = built.builtAt.UTC().Format(time.RFC3339Nano)
		audit.Authority = maintenanceAuthorityFindings(*built, offset, limit)
		return ctx.Err()
	})
	if err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}

	present, err := m.auditMemories(ctx, view, offset, limit, &audit)
	if err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	var legacy *maintenanceLegacyEdges
	if maintenanceAuditDebugEnabled(ctx, m.log) {
		legacy = &maintenanceLegacyEdges{}
	}
	if err := m.auditEdges(ctx, view, present, offset, limit, &audit, legacy); err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	if err := m.auditCoverage(ctx, view, &audit); err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceMaintenanceAudit{}, err
	}

	logFields := []any{"module", "palace", "op", "maintenance_audit",
		"db", in.Database, "gen_seq", generation.Sequence, "digest", projectionDigestPrefix(generation.Digest),
		"total", audit.Memories, "empty_subject", audit.EmptySubjectTotal,
		"dangling_edges", audit.DanglingEdgeTotal,
		"fork_heads", audit.Authority.ForkHeadTotal, "collapse", audit.Authority.Collapse,
		"bundles", audit.Authority.ConflictTotal, "dur_ms", time.Since(started).Milliseconds(), "outcome", "ok"}
	if audit.CoverageUnavailable != "" {
		logFields = append(logFields, "coverage_unavailable", audit.CoverageUnavailable)
	} else {
		logFields = append(logFields, "missing_vector", audit.MissingVector)
	}
	if legacy != nil && (legacy.unclassified > 0 || legacy.ambiguous > 0) {
		writer, _ := seam.WriterFrom(ctx)
		operation := writer.OperationID
		if operation == "" {
			operation = string(seam.NewOpaqueID())
		}
		logFields = append(logFields, "operation_id", operation, "graph_revision", generation.GraphRevision,
			"unclassified_rows", legacy.unclassified, "classified_on_read", legacy.classifiedOnRead,
			"ambiguous_rows", legacy.ambiguous, "ambiguous_samples", legacy.samples,
			"ambiguous_samples_omitted", legacy.ambiguous-len(legacy.samples))
	}
	m.log.DebugContext(ctx, "palace maintenance audit", logFields...)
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
