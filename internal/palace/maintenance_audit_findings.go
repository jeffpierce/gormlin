package palace

// maintenance_audit_findings.go — W-native. Reference only:
// internal/palace/engine_maintenance.go (AllEdges) and
// internal/agent/tools/palace/palace_maintenance.go (intraDBAnomalies, preview).
// Named split of maintenance_audit.go at a function boundary for CLAUDE.md's
// 300-line bound: this file carries the edge pass, the coverage delegation, the
// authority findings and the shared paging and preview helpers;
// maintenance_audit.go carries the service and the memory pass. Same header: see
// maintenance_audit.go.

import (
	"context"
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
		class, ambiguity := ClassifyLegacyRowClass(row)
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

// auditCoverage reads the vector half from palace-index-coverage.v1.md. A coverage
// read that cannot answer sets CoverageUnavailable with its cause; audit never
// falls back to counting vectors itself, because two counts over one snapshot is
// exactly the disagreement this delegation exists to prevent.
func (m *MaintenanceService) auditCoverage(ctx context.Context, database string, audit *seam.PalaceMaintenanceAudit) {
	if m.coverage == nil {
		audit.CoverageUnavailable = "index_coverage_unwired"
		return
	}
	reply, err := m.coverage.Read(ctx, m.source, seam.PalaceIndexCoverageQuery{Database: database})
	if err != nil {
		audit.CoverageUnavailable = CauseProjectionUnavailable
		m.log.Warn("palace maintenance audit coverage unavailable", "module", "palace",
			"effect", "the audit omits index coverage",
			"op", "maintenance_audit", "db", database, "cause", err.Error())
		return
	}
	audit.MissingVector, audit.Embedded = reply.Missing, reply.Embedded
	cohorts := []seam.PalaceMaintenanceCohort{{
		Model: reply.Cohort.Model, InputScheme: reply.Cohort.InputScheme,
		ModelDigest: reply.Cohort.ModelDigest, Dimensions: reply.Cohort.Dimensions,
		Memories: reply.Embedded, Archived: reply.Archived,
	}}
	for _, other := range reply.OtherCohorts {
		cohorts = append(cohorts, seam.PalaceMaintenanceCohort{
			Model: other.Model, InputScheme: other.InputScheme, ModelDigest: other.ModelDigest,
			Dimensions: other.Dimensions, Memories: other.Memories, Archived: other.Archived,
		})
	}
	audit.Cohorts = cohorts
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
		ForkHeadTotal:  len(built.forkHeads),
		ForkHeads:      authorityReceiptsWire(maintenancePageSlice(built.forkHeads, offset, limit)),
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
// quarry's preview, unchanged.
func maintenancePreview(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}
