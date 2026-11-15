package palace

import "unsafe"

// citationFootprintSize conservatively estimates each retained table, backing
// slice and key, including resolution, presence and drift evidence. The bound
// is approximate heap accounting, not a measurement of allocator residency.
func citationFootprintSize(result citationRebuildResult) (entries, approxBytes int) {
	const overhead = 64
	refBytes := int(unsafe.Sizeof(MemoryRef{}))
	postingBytes := int(unsafe.Sizeof(CitationPosting{}))
	if result.index != nil {
		result.index.mu.RLock()
		for source, targets := range result.index.forward {
			entries += 1 + len(targets)
			approxBytes += overhead + refBytes + len(source.Database) + cap(targets)*refBytes
			for _, target := range targets {
				approxBytes += len(target.Database)
			}
		}
		for target, sources := range result.index.backlinks {
			entries += 1 + len(sources)
			approxBytes += overhead + refBytes + len(target.Database) + cap(sources)*refBytes
			for _, source := range sources {
				approxBytes += len(source.Database)
			}
		}
		for ref := range result.index.archived {
			entries++
			approxBytes += overhead + refBytes + len(ref.Database)
		}
		result.index.mu.RUnlock()
	}
	for posting := range result.resolved {
		entries++
		approxBytes += overhead + postingBytes + len(posting.Source.Database) + len(posting.Target.Database)
	}
	for ref := range result.present {
		entries++
		approxBytes += overhead + refBytes + len(ref.Database)
	}
	entries += len(result.desiredCross)
	approxBytes += cap(result.desiredCross) * postingBytes
	for _, posting := range result.desiredCross {
		approxBytes += len(posting.Source.Database) + len(posting.Target.Database)
	}
	entries += len(result.perDB)
	approxBytes += cap(result.perDB) * int(unsafe.Sizeof(CitationDrift{}))
	for _, drift := range result.perDB {
		approxBytes += len(drift.Database) + len(drift.Quarantined)
		entries += len(drift.Missing) + len(drift.Extra)
		approxBytes += (cap(drift.Missing) + cap(drift.Extra)) * postingBytes
		for _, posting := range drift.Missing {
			approxBytes += len(posting.Source.Database) + len(posting.Target.Database)
		}
		for _, posting := range drift.Extra {
			approxBytes += len(posting.Source.Database) + len(posting.Target.Database)
		}
	}
	return entries, approxBytes
}
