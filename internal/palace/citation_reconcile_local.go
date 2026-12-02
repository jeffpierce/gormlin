// ported from the earlier implementation.
//
// Divergences: the diff half ports — desired-pair set from
// resolved same-database postings, stored-pair set from citation-class rows
// (RelationType "references", EdgeClass 2), Missing/Extra with
// sortCitationPostings. Stored rows come from View.EachEdge in the seam's
// deterministic order instead of ranging e.outEdges under e.mu, since a View
// needs no lock at all. Quarantined reports CitationQuarantineNotObserved:
// Engine.EdgeClassQuarantine has no port in v1, because the
// classifier that would refuse a row to quarantine is
// the authority maintenance stage's, not this projection's. The apply half
// owns bytes and lives with the store, not here: memory writes keep citation
// edges in step (citation_edges_write.go) and palace_citations repair
// backfills them (citation_edges_repair.go); this diff stays read-only.
package palace

import (
	"context"
	"sort"
)

// localCitationPair identifies a same-database citation by memory ID alone.
type localCitationPair struct {
	source int64
	target int64
}

// reconcileLocalCitations compares the desired same-database citation
// postings for one database against the citation-class edges the View holds.
// References to another database belong to reconcileCrossCitations and are
// ignored here without error. This is a read-only diff: dryRun is always
// true, because the projection never writes.
func reconcileLocalCitations(ctx context.Context, database string, view View, desired map[int64][]MemoryRef) (CitationDrift, error) {
	drift := CitationDrift{Database: database, Quarantined: CitationQuarantineNotObserved}

	desiredPairs := make(map[localCitationPair]struct{})
	for sourceID, refs := range desired {
		if err := ctx.Err(); err != nil {
			return CitationDrift{}, err
		}
		for _, ref := range refs {
			if ref.Database != database {
				continue
			}
			desiredPairs[localCitationPair{source: sourceID, target: ref.ID}] = struct{}{}
		}
	}

	storedPairs := make(map[localCitationPair]struct{})
	if err := view.EachEdge(ctx, func(edge Edge) bool {
		if edge.RelationType == RelationReferences && edge.Class == EdgeClassCitation {
			storedPairs[localCitationPair{source: edge.SourceID, target: edge.TargetID}] = struct{}{}
		}
		return true
	}); err != nil {
		return CitationDrift{}, err
	}

	for pair := range desiredPairs {
		if err := ctx.Err(); err != nil {
			return CitationDrift{}, err
		}
		if _, stored := storedPairs[pair]; stored {
			continue
		}
		drift.Missing = append(drift.Missing, localCitationPosting(database, pair))
	}
	for pair := range storedPairs {
		if err := ctx.Err(); err != nil {
			return CitationDrift{}, err
		}
		if _, wanted := desiredPairs[pair]; wanted {
			continue
		}
		drift.Extra = append(drift.Extra, localCitationPosting(database, pair))
	}

	sortCitationPostings(drift.Missing)
	sortCitationPostings(drift.Extra)
	return drift, nil
}

func localCitationPosting(database string, pair localCitationPair) CitationPosting {
	return CitationPosting{
		Source: MemoryRef{Database: database, ID: pair.source},
		Target: MemoryRef{Database: database, ID: pair.target},
	}
}

func sortCitationPostings(postings []CitationPosting) {
	sort.Slice(postings, func(i, j int) bool {
		left, right := postings[i], postings[j]
		if left.Source.Database != right.Source.Database {
			return left.Source.Database < right.Source.Database
		}
		if left.Source.ID != right.Source.ID {
			return left.Source.ID < right.Source.ID
		}
		if left.Target.Database != right.Target.Database {
			return left.Target.Database < right.Target.Database
		}
		return left.Target.ID < right.Target.ID
	})
}
