// citation_reconcile_cross.go — read-only diff of resolved cross-database
// citation postings against the byte owner's stored citation-class rows.
// v1.1's explicit write repair remains with Palace maintenance.
package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileCrossCitations compares one immutable citation build with a fresh,
// detached read of the crosslink owner. The scope is copied from that build,
// never widened from the stored row set or catalog.
func reconcileCrossCitations(ctx context.Context, desired []CitationPosting, scope []string, rows CrosslinkRowSource) (CitationDrift, uint64, error) {
	drift := CitationDrift{Quarantined: CitationQuarantineNotObserved}
	if rows == nil {
		drift.StoredUnavailable = true
		return drift, 0, nil
	}
	stored, revision, err := rows.CrosslinkRows(ctx)
	if err != nil {
		return CitationDrift{}, 0, err
	}
	inScope := make(map[string]bool, len(scope))
	for _, database := range scope {
		inScope[database] = true
	}
	desiredSet := make(map[citationCrossPair]struct{}, len(desired))
	for _, posting := range desired {
		if posting.Source.Database == posting.Target.Database || !inScope[posting.Source.Database] || !inScope[posting.Target.Database] ||
			!seam.PalaceVisible(ctx, posting.Source.Database) || !seam.PalaceVisible(ctx, posting.Target.Database) {
			continue
		}
		desiredSet[citationCrossPair{source: posting.Source, target: posting.Target}] = struct{}{}
	}
	storedSet := make(map[citationCrossPair]struct{})
	for _, row := range stored {
		if row.Class != EdgeClassCitation || row.RelationType != RelationReferences || row.SourceDB == row.TargetDB ||
			!inScope[row.SourceDB] || !inScope[row.TargetDB] || !seam.PalaceVisible(ctx, row.SourceDB) || !seam.PalaceVisible(ctx, row.TargetDB) {
			continue
		}
		storedSet[citationCrossPair{source: MemoryRef{Database: row.SourceDB, ID: row.SourceID},
			target: MemoryRef{Database: row.TargetDB, ID: row.TargetID}}] = struct{}{}
	}
	for pair := range desiredSet {
		if _, found := storedSet[pair]; !found {
			drift.Missing = append(drift.Missing, CitationPosting{Source: pair.source, Target: pair.target})
		}
	}
	for pair := range storedSet {
		if _, found := desiredSet[pair]; !found {
			drift.Extra = append(drift.Extra, CitationPosting{Source: pair.source, Target: pair.target})
		}
	}
	sortCitationPostings(drift.Missing)
	sortCitationPostings(drift.Extra)
	return drift, revision, nil
}

type citationCrossPair struct {
	source MemoryRef
	target MemoryRef
}

var _ CrosslinkRowSource = (*Store)(nil)
