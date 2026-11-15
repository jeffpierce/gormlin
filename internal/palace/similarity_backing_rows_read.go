package palace

import (
	"context"
	"errors"
	"math"
)

// finalize marks reciprocal evidence against the complete, pre-reciprocal
// postings. It publishes nothing; the owner decides when the files are ready.
func (b *similarityBacking) finalize(ctx context.Context, policy SimilarityPolicy) (stats SimilarityStats, entries int, err error) {
	if b == nil || b.failed || b.finalized || b.index == nil || b.rows == nil {
		return SimilarityStats{}, 0, errors.New("similarity backing cannot be finalized")
	}
	defer func() {
		if err != nil {
			b.failed = true
		}
	}()
	for sourceIndex := int64(0); sourceIndex < b.count; sourceIndex++ {
		if err = memoryContext(ctx); err != nil {
			return SimilarityStats{}, 0, err
		}
		var source similarityDiskIndex
		source, err = b.indexAt(sourceIndex)
		if err != nil {
			return SimilarityStats{}, 0, err
		}
		admitted := 0
		for i := uint32(0); i < source.count; i++ {
			if err = memoryContext(ctx); err != nil {
				return SimilarityStats{}, 0, err
			}
			var record SimilarityRecord
			record, _, err = b.rowAt(source, i)
			if err != nil {
				return SimilarityStats{}, 0, err
			}
			var reverse similarityDiskIndex
			var found bool
			reverse, found, err = b.lookup(ctx, record.Target)
			if err != nil {
				return SimilarityStats{}, 0, err
			}
			reciprocal := false
			if found {
				for j := uint32(0); j < reverse.count; j++ {
					if err = memoryContext(ctx); err != nil {
						return SimilarityStats{}, 0, err
					}
					var candidate SimilarityRecord
					candidate, _, err = b.rowAt(reverse, j)
					if err != nil {
						return SimilarityStats{}, 0, err
					}
					if candidate.Target == source.id {
						reciprocal = true
						break
					}
				}
			}
			if reciprocal {
				if err = b.markReciprocal(source, i); err != nil {
					return SimilarityStats{}, 0, err
				}
			}
			if policy.RequireReciprocal && !reciprocal {
				continue
			}
			if stats.Records == math.MaxInt {
				return SimilarityStats{}, 0, errors.New("similarity statistics overflow")
			}
			admitted++
			stats.Records++
			if reciprocal {
				stats.Reciprocal++
			}
		}
		if admitted > 0 {
			if stats.Sources == math.MaxInt {
				return SimilarityStats{}, 0, errors.New("similarity statistics overflow")
			}
			stats.Sources++
		}
	}
	if err = memoryContext(ctx); err != nil {
		return SimilarityStats{}, 0, err
	}
	b.requireReciprocal = policy.RequireReciprocal
	b.finalized = true
	return stats, stats.Records, nil
}

func (b *similarityBacking) read(ctx context.Context, sourceID int64, opts SimilarityQueryOptions) ([]SimilarityRecord, error) {
	if b == nil || b.failed || !b.finalized || b.index == nil || b.rows == nil {
		return nil, errors.New("similarity backing is unavailable")
	}
	entry, found, err := b.lookup(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if !found || (!opts.IncludeArchived && entry.archived) {
		return nil, nil
	}
	var records []SimilarityRecord
	for i := uint32(0); i < entry.count; i++ {
		if err = memoryContext(ctx); err != nil {
			return nil, err
		}
		record, archived, rowErr := b.rowAt(entry, i)
		if rowErr != nil {
			return nil, rowErr
		}
		if (!opts.IncludeArchived && archived) || record.Score < opts.MinScore || ((b.requireReciprocal || opts.ReciprocalOnly) && !record.Reciprocal) {
			continue
		}
		records = append(records, record)
		if opts.Limit > 0 && len(records) >= opts.Limit {
			break
		}
	}
	return records, nil
}
