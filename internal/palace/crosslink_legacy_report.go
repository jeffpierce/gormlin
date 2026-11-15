package palace

// crosslink_legacy_report.go — the classify-on-read report type, its accessor and
// its receipt line. Split from crosslink_legacy_import.go at a type boundary for
// the 300-line file limit; that file's header governs this one.
//
// This is the reporting half of "quarantined, counted and reported" and of the
// quarantine report: the counts and the per-row evidence are
// readable without a log scrape, so authority-maintenance's audit item consumes
// this rather than re-deriving it.

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CrosslinkImportReport is the operator-readable account of one adoption: what
// was read, what each row's class came from, and the full evidence for every row
// the classifier refused. It is a report, not a repair: nothing in it was written
// back, and two adoptions of the same bytes produce the same report.
type CrosslinkImportReport struct {
	// Source is one of the crosslinkImportSource* values and Path is the exact
	// file read, so a receipt names the bytes rather than "the catalog".
	Source, Path string
	// Databases is how many catalog entries the file carried. Total is how many
	// cross-edge slots it carried and Adopted how many became rows; the
	// difference is Skipped, which counts nil slots alone.
	Databases, Total, Adopted, Skipped int
	// The four class outcomes, which together equal Adopted. StoredClass is a row
	// that arrived with a recognized class (1-4) and kept it. ClassifiedOnRead is
	// a class-0 row the classifier could class. Quarantined is a class-0 row it
	// refused, still at class 0. OpenClass is a stored number outside the
	// table: the enum stays open at storage, so the value stays visible and is
	// never parsed into a semantic claim.
	StoredClass, ClassifiedOnRead, Quarantined, OpenClass int
	// NextCrossID is the first assignable provenance handle after adoption and
	// Revision the crosslink revision the file carried (0 for a legacy file,
	// which has no such field).
	NextCrossID int64
	Revision    uint64
	// ByClass counts adopted rows by their effective class name and ByReason
	// counts refusals by LegacyAmbiguous* code.
	ByClass, ByReason map[string]int
	// Quarantine is every refused row with its raw storage coordinates and the
	// classifier's reason. Rows stay in the graph; this is a detached copy.
	Quarantine []AmbiguousLegacyRow
}

// newCrosslinkImportReport returns an empty report with its maps ready, so a
// caller never has to nil-check one and an empty adoption still reports zeroes
// rather than absent state.
func newCrosslinkImportReport(source, path string) CrosslinkImportReport {
	return CrosslinkImportReport{Source: source, Path: path,
		ByClass: map[string]int{}, ByReason: map[string]int{},
		Quarantine: make([]AmbiguousLegacyRow, 0)}
}

// LegacyCrosslinkImport reports the last adoption this Store performed, or nil
// when it opened with no crosslink bytes at all. It is the reporting half of
// "quarantined, counted and reported": the count and the evidence
// are readable without a log scrape, and authority-maintenance's audit item
// consumes this rather than re-deriving it. An unsupported metadata shape
// returns an error instead of an aliased or incomplete report.
func (s *Store) LegacyCrosslinkImport() (*CrosslinkImportReport, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := s.crosslinks
	if state == nil || state.imported == nil {
		return nil, nil
	}
	return state.imported.detached()
}

// detached copies a report so a caller cannot mutate the Store's copy through
// the maps or the quarantine slice it was handed.
func (r *CrosslinkImportReport) detached() (*CrosslinkImportReport, error) {
	if r == nil {
		return nil, nil
	}
	out := *r
	if r.ByClass != nil {
		out.ByClass = make(map[string]int, len(r.ByClass))
		for key, value := range r.ByClass {
			out.ByClass[key] = value
		}
	}
	if r.ByReason != nil {
		out.ByReason = make(map[string]int, len(r.ByReason))
		for key, value := range r.ByReason {
			out.ByReason[key] = value
		}
	}
	if r.Quarantine != nil {
		out.Quarantine = make([]AmbiguousLegacyRow, len(r.Quarantine))
		for i, value := range r.Quarantine {
			row, err := detachedLegacyGraphRow(value.Row)
			if err != nil {
				return nil, err
			}
			out.Quarantine[i] = value
			out.Quarantine[i].Row = row
		}
	}
	return &out, nil
}

// crosslinkImportDiagnostic is the palace.crosslink module's
// crosslink_legacy_import operation. It is emitted as a RECEIPT rather than only
// under debug, because an adoption that quarantined rows is durable operational
// news: the rows are visible but unclassed until a human looks. Storage
// coordinates travel in the report, not in this line; no memory subject,
// content, keyword, vector or metadata ever appears.
func crosslinkImportDiagnostic(log *slog.Logger, report CrosslinkImportReport, started time.Time) {
	if log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", "crosslink_legacy_import",
		"receipt", true, "source", report.Source, "path", report.Path,
		"databases", report.Databases, "rows", report.Total, "adopted", report.Adopted,
		"skipped_nil", report.Skipped, "stored_class", report.StoredClass,
		"classified_on_read", report.ClassifiedOnRead, "quarantined", report.Quarantined,
		"open_class", report.OpenClass, "next_cross_id", report.NextCrossID,
		"crosslink_revision", report.Revision, "by_class", report.ByClass,
		"by_reason", report.ByReason, "migration_file", false,
		"duration_ms", time.Since(started).Milliseconds()}
	if report.Quarantined > 0 || report.OpenClass > 0 {
		log.Warn("palace crosslink legacy import", args...)
		return
	}
	log.Info("palace crosslink legacy import", args...)
}
