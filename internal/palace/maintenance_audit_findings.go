package palace

// maintenance_audit_findings.go — Gormlin-native; nothing ported.
// The earlier implementation had AllEdges and intraDBAnomalies/preview helpers.
// Named split of maintenance_audit.go at a function boundary for the
// 300-line file limit: this file carries the edge pass, the coverage delegation, the
// authority findings and the shared paging and preview helpers;
// maintenance_audit.go carries the service and the memory pass. Same header: see
// maintenance_audit.go.

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// auditEdges walks every edge row once: dangling rows whose endpoint no longer
// resolves, and the unclassified relation labels the frozen table refuses, grouped
// by label with the classifier's own machine-readable reason. A dangling row is not
// an expected finding — the delete path sweeps both adjacency directions — so a hit
// means snapshot damage or a delete regression, and v1 reports it rather than
// repairing it.
func (m *MaintenanceService) auditEdges(ctx context.Context, view View, present map[int64]struct{},
	offset, limit int, audit *seam.PalaceMaintenanceAudit) error {
	dangling := make([]seam.PalaceMaintenanceDanglingEdge, 0)
	byLabel := map[string]*seam.PalaceMaintenanceUnclassifiedRelation{}
	var metadataErr error
	err := view.EachEdge(ctx, func(edge Edge) bool {
		_, haveSource := present[edge.SourceID]
		_, haveTarget := present[edge.TargetID]
		if !haveSource || !haveTarget {
			row := LegacyRowFromEdge(audit.Database, edge)
			dangling = append(dangling, seam.PalaceMaintenanceDanglingEdge{
				SourceID: edge.SourceID, TargetID: edge.TargetID, RelationType: edge.RelationType,
				Class: int(edge.Class), MissingSource: !haveSource, MissingTarget: !haveTarget,
				Evidence: legacyGraphRowEvidence(row),
			})
		}
		if edge.Class == EdgeClassUnclassified {
			audit.UnclassifiedRows++
		}
		row := LegacyRowFromEdge(audit.Database, edge)
		class, ambiguity, err := ClassifyLegacyRowClass(row)
		if err != nil {
			metadataErr = projectionUnavailable("The Palace graph metadata cannot be detached safely.", "metadata_detach_unsupported")
			return false
		}
		if ambiguity == nil {
			if edge.Class == EdgeClassUnclassified && class != EdgeClassUnclassified {
				audit.ClassifiedOnRead++
			}
			return true
		}
		finding := byLabel[edge.RelationType]
		if finding == nil {
			finding = &seam.PalaceMaintenanceUnclassifiedRelation{
				RelationType: edge.RelationType, Reason: ambiguity.Reason,
				Example: legacyGraphRowEvidence(ambiguity.Row),
			}
			byLabel[edge.RelationType] = finding
		}
		finding.Rows++
		return true
	})
	if err != nil {
		return err
	}
	if metadataErr != nil {
		return metadataErr
	}
	sort.Slice(dangling, func(i, j int) bool {
		if dangling[i].SourceID != dangling[j].SourceID {
			return dangling[i].SourceID < dangling[j].SourceID
		}
		if dangling[i].TargetID != dangling[j].TargetID {
			return dangling[i].TargetID < dangling[j].TargetID
		}
		return dangling[i].RelationType < dangling[j].RelationType
	})
	audit.DanglingEdgeTotal = len(dangling)
	audit.DanglingEdges = maintenancePageSlice(dangling, offset, limit)

	labels := make([]seam.PalaceMaintenanceUnclassifiedRelation, 0, len(byLabel))
	for _, finding := range byLabel {
		labels = append(labels, *finding)
	}
	sort.Slice(labels, func(i, j int) bool { return labels[i].RelationType < labels[j].RelationType })
	audit.UnclassifiedRelationTotal = len(labels)
	audit.UnclassifiedRelations = maintenancePageSlice(labels, offset, limit)
	return nil
}

// auditCoverage reads the vector half from the index-coverage projection. A coverage
// read that cannot answer sets CoverageUnavailable with its cause; audit never
// falls back to counting vectors itself, because two counts over one snapshot is
// exactly the disagreement this delegation exists to prevent.
// SetCoveragePin installs the composition-owned live config/cohort reader.
// It is set before the service is exposed and never mutated during reads.
func (m *MaintenanceService) SetCoveragePin(pin func(context.Context) (VectorCohort, uint64, error)) {
	m.coveragePin = pin
}

func (m *MaintenanceService) auditCoverage(ctx context.Context, view View, audit *seam.PalaceMaintenanceAudit) error {
	if m.coverage == nil {
		audit.CoverageUnavailable = "index_coverage_unwired"
		return nil
	}
	var cohort VectorCohort
	var revision uint64
	var err error
	if m.coveragePin == nil {
		audit.CoverageUnavailable = "coverage_pin_unavailable"
		return nil
	}
	cohort, revision, err = m.coveragePin(ctx)
	if err != nil {
		return m.auditCoverageFailure(ctx, view.Database(), audit, err, "coverage_pin_unavailable")
	}
	reply, err := m.coverage.ReadScoped(ctx, view, cohort, revision, seam.PalaceArchiveAll, func(int64) bool { return true })
	if err != nil {
		return m.auditCoverageFailure(ctx, view.Database(), audit, err, CauseProjectionUnavailable)
	}
	gen := view.Generation()
	if reply.Database != view.Database() || reply.Generation.Sequence != gen.Sequence || reply.Generation.Digest != gen.Digest ||
		reply.Generation.GraphRevision != gen.GraphRevision || reply.State != string(ProjectionReady) ||
		reply.Scope != "eligible" || reply.Archive != seam.PalaceArchiveAll || reply.ConfigRevision != revision ||
		reply.Cohort.Model != cohort.Model || reply.Cohort.InputScheme != cohort.InputScheme ||
		reply.Cohort.ModelDigest != cohort.ModelDigest || reply.Cohort.Dimensions != cohort.Dimensions ||
		!reply.CohortQualified || reply.Embedded == nil || reply.EmbeddedArchived == nil {
		audit.CoverageUnavailable = "coverage_unqualified"
		m.log.Warn("palace maintenance audit coverage unavailable", "module", "palace", "op", "maintenance_audit", "db", view.Database(), "cause", audit.CoverageUnavailable)
		return nil
	}
	audit.MissingVector, audit.Embedded = reply.Missing, *reply.Embedded
	cohorts := []seam.PalaceMaintenanceCohort{{
		Model: reply.Cohort.Model, InputScheme: reply.Cohort.InputScheme,
		ModelDigest: reply.Cohort.ModelDigest, Dimensions: reply.Cohort.Dimensions,
		Memories: *reply.Embedded, Archived: *reply.EmbeddedArchived,
	}}
	for _, other := range reply.OtherCohorts {
		cohorts = append(cohorts, seam.PalaceMaintenanceCohort{
			Model: other.Model, InputScheme: other.InputScheme, ModelDigest: other.ModelDigest,
			Dimensions: other.Dimensions, Memories: other.Memories, Archived: other.Archived,
		})
	}
	audit.Cohorts = cohorts
	return nil
}

func (m *MaintenanceService) auditCoverageFailure(ctx context.Context, database string, audit *seam.PalaceMaintenanceAudit, err error, cause string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	audit.CoverageUnavailable = cause
	m.log.Warn("palace maintenance audit coverage unavailable", "module", "palace", "effect", "the audit omits index coverage", "op", "maintenance_audit", "db", database, "cause", cause)
	return nil
}

// maintenanceAuthorityFindings renders the authority half of one built state, paged
// the same way as every other finding list.
func maintenanceAuthorityFindings(built authorityBuilt, offset, limit int) seam.PalaceMaintenanceAuthorityFindings {
	nodes := make([]NodeRef, 0, len(built.claims))
	seen := make(map[NodeRef]struct{}, len(built.claims))
	for _, claim := range built.claims {
		for _, node := range []NodeRef{claim.From, claim.To} {
			if _, ok := seen[node]; ok {
				continue
			}
			seen[node] = struct{}{}
			nodes = append(nodes, node)
		}
	}
	conflicts := BuildContradictionBundles(authoritySortNodes(nodes), built.claims)
	return seam.PalaceMaintenanceAuthorityFindings{
		Claims: len(built.claims), Excluded: len(built.excluded),
		Collapse: built.collapse, CollapseCause: built.collapseCause,
		ForkHeadTotal:     len(built.forkHeads),
		ForkHeads:         authorityReceiptsWire(maintenancePageSlice(built.forkHeads, offset, limit)),
		ForkHeadsComplete: built.skippedRows == 0 && built.forkCycles == 0,
		ForkHeadCycles:    built.forkCycles, ForkHeadSkippedSourceRows: built.skippedRows,
		ConflictTotal:  len(conflicts),
		Conflicts:      authorityConflictsWire(maintenancePageSlice(conflicts, offset, limit)),
		WriteForkTotal: len(built.writeForks),
		WriteForks:     authorityReceiptsWire(maintenancePageSlice(built.writeForks, offset, limit)),
	}
}

// maintenancePage validates the shared page window. An out-of-range page is
// ERR-PROTOCOL-UNQUALIFIED, never a silently clamped window that would report a
// truncated finding set as complete.
func maintenancePage(offset, limit int) (int, int, error) {
	if offset < 0 {
		return 0, 0, projectionRefused("The Palace audit page offset is out of range.", "page_out_of_range")
	}
	if limit < 0 || limit > seam.PalaceMaintenanceAuditFindingPageBound {
		return 0, 0, projectionRefused("The Palace audit page limit is out of range.", "page_out_of_range")
	}
	if limit == 0 {
		limit = seam.PalaceMaintenanceAuditFindingPageBound
	}
	return offset, limit, nil
}

// maintenancePageSlice returns one page of rows. An offset past the end is an empty
// page, not an error: the total beside it already tells the caller where the end is.
func maintenancePageSlice[T any](rows []T, offset, limit int) []T {
	if offset >= len(rows) {
		return make([]T, 0)
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	page := make([]T, end-offset)
	copy(page, rows[offset:end])
	return page
}

// maintenancePreview returns the first n runes of s, rune-safe: content can contain
// multi-byte characters and byte-slicing risks cutting one in half. This is the
// earlier implementation's preview, unchanged.
func maintenancePreview(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}
