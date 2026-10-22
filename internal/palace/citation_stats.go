// ported from gormlin-app internal/palace/citation_stats.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergence: Stats' last-pass argument gains OutOfScope (citation_types.go's
// ResolveTotals), reported straight through into CitationStats.OutOfScope,
// and Quarantined becomes the typed CitationQuarantineStatus fed by the
// caller rather than an int (ruling 36). Otherwise unchanged: posting counts
// computed from the index, resolver totals supplied by the pass, no call into
// another component.
package palace

// Stats returns a snapshot of the citation index counts and the resolver
// totals supplied by the caller. All map reads happen under the index read
// lock; this method does not call into, or mutate, any other component.
func (ci *CitationIndex) Stats(last ResolveTotals, quarantined CitationQuarantineStatus) CitationStats {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	stats := CitationStats{
		Dangling:        last.Dangling,
		OutOfScope:      last.OutOfScope,
		SelfRefsSkipped: last.SelfRefsSkipped,
		Quarantined:     quarantined,
		ArchivedSources: len(ci.archived),
	}

	for source, targets := range ci.forward {
		if len(targets) == 0 {
			continue
		}
		stats.Sources++
		stats.Postings += len(targets)
		for _, target := range targets {
			if source.Database != target.Database {
				stats.CrossDB++
			}
		}
	}

	for _, sources := range ci.backlinks {
		if len(sources) > 0 {
			stats.Targets++
		}
	}
	return stats
}
