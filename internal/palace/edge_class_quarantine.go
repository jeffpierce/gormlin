// ported from gormlin-app internal/palace/edge_class_backfill.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Named split of edge_class_classify.go at a function boundary for CLAUDE.md's
// 300-line bound: this file carries the quarantine report (the quarry's
// Engine.EdgeClassQuarantine, adapted to a View) and edge_class_classify.go carries
// the classifier the report calls. Same header, same divergences, same not-carried
// tests: see edge_class_classify.go.
package palace

import (
	"context"
	"sort"
)

// EdgeClassQuarantineReport is the operator-readable account of unclassified edge
// rows the legacy classifier refused. Rows remain in the graph exactly as stored;
// this is a detached report of the evidence and the classifier's reason for
// refusing to assign a class. It is ruling 36's quarantine report: until a
// consumer reads it, palace-citations.v1.md's drift answers `not-observed`.
type EdgeClassQuarantineReport struct {
	Database     string
	Generation   Generation
	Unclassified int
	Classified   int
	Refused      int
	Rows         []AmbiguousLegacyRow
	ByReason     map[string]int
}

// ClassifyViewEdgeClasses walks view's edges once and reports what classify-on-read
// makes of every unclassified row: how many acquired a class, how many the
// classifier refused, and the full evidence for each refusal. It writes nothing —
// classify-on-read has no migration file (ruling 13) — so two calls over one
// Generation produce identical reports.
func ClassifyViewEdgeClasses(ctx context.Context, view View) (EdgeClassQuarantineReport, error) {
	report := EdgeClassQuarantineReport{ByReason: make(map[string]int), Rows: make([]AmbiguousLegacyRow, 0)}
	if view == nil {
		return report, projectionUnavailable(
			"The Palace edge-class classifier has no view to read.", CauseProjectionUnavailable)
	}
	report.Database, report.Generation = view.Database(), view.Generation()

	err := view.EachEdge(ctx, func(edge Edge) bool {
		if edge.Class != EdgeClassUnclassified {
			return true
		}
		report.Unclassified++
		_, ambiguity := ClassifyStoredEdgeClass(report.Database, edge)
		if ambiguity == nil {
			report.Classified++
			return true
		}
		report.Rows = append(report.Rows, *ambiguity)
		report.ByReason[ambiguity.Reason]++
		return true
	})
	if err != nil {
		return EdgeClassQuarantineReport{}, err
	}
	report.Refused = len(report.Rows)
	sortQuarantineRows(report.Rows)
	return report, nil
}

// sortQuarantineRows is the quarry's total order over refused rows, unchanged, so
// a paged findings surface is stable across reads.
func sortQuarantineRows(rows []AmbiguousLegacyRow) {
	sort.Slice(rows, func(i, j int) bool {
		left, right := rows[i], rows[j]
		if left.Row.SourceDB != right.Row.SourceDB {
			return left.Row.SourceDB < right.Row.SourceDB
		}
		if left.Row.SourceID != right.Row.SourceID {
			return left.Row.SourceID < right.Row.SourceID
		}
		if left.Row.TargetDB != right.Row.TargetDB {
			return left.Row.TargetDB < right.Row.TargetDB
		}
		if left.Row.TargetID != right.Row.TargetID {
			return left.Row.TargetID < right.Row.TargetID
		}
		if left.Row.RelationType != right.Row.RelationType {
			return left.Row.RelationType < right.Row.RelationType
		}
		return left.Reason < right.Reason
	})
}
