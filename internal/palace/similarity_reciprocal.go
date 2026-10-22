package palace

// Provenance: ported from gormlin-app internal/palace/similarity_reciprocal.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Ref type only:
// MarkReciprocal and FilterSimilarityNeighborhoods stay
// whole-corpus passes over the complete projection, which is always complete
// because the rebuild is whole-view (palace-similarity.v1.md, "Algorithm and
// determinism").

// MarkReciprocal returns a detached copy of nbs with each record's Reciprocal
// flag set from the admitted posting lists. A record is reciprocal only when
// its target has a neighborhood whose records include the original source.
// The input slice and every Records slice are left untouched.
//
// If duplicate neighborhoods for one source are supplied, their admitted
// records are treated as one union. The result is therefore independent of
// which duplicate neighborhood happens to be encountered first.
func MarkReciprocal(nbs []SimilarityNeighborhood) []SimilarityNeighborhood {
	marked := cloneSimilarityNeighborhoods(nbs)
	if len(nbs) == 0 {
		return marked
	}

	admitted := make(map[int64]map[int64]struct{}, len(nbs))
	for _, neighborhood := range nbs {
		targets := admitted[neighborhood.Source]
		if targets == nil {
			targets = make(map[int64]struct{}, len(neighborhood.Records))
			admitted[neighborhood.Source] = targets
		}
		for _, record := range neighborhood.Records {
			targets[record.Target] = struct{}{}
		}
	}

	for neighborhoodIndex := range marked {
		for recordIndex := range marked[neighborhoodIndex].Records {
			record := &marked[neighborhoodIndex].Records[recordIndex]
			_, reciprocal := admitted[record.Target][marked[neighborhoodIndex].Source]
			record.Reciprocal = reciprocal
		}
	}
	return marked
}

// FilterSimilarityNeighborhoods returns a detached copy of nbs after applying
// the reciprocal admission policy. RequireReciprocal=false is deliberately a
// no-op on values: it copies the neighborhoods but does not recompute or
// change any Reciprocal flags. When RequireReciprocal=true, reciprocal flags
// are recomputed from the complete input and non-reciprocal records are
// removed from their source's admitted set. Neighborhoods themselves remain,
// including those whose admitted set becomes empty.
func FilterSimilarityNeighborhoods(nbs []SimilarityNeighborhood, policy SimilarityPolicy) []SimilarityNeighborhood {
	if !policy.RequireReciprocal {
		return cloneSimilarityNeighborhoods(nbs)
	}

	filtered := MarkReciprocal(nbs)
	for neighborhoodIndex := range filtered {
		records := filtered[neighborhoodIndex].Records[:0]
		for _, record := range filtered[neighborhoodIndex].Records {
			if record.Reciprocal {
				records = append(records, record)
			}
		}
		filtered[neighborhoodIndex].Records = records
	}
	return filtered
}

func cloneSimilarityNeighborhoods(nbs []SimilarityNeighborhood) []SimilarityNeighborhood {
	if nbs == nil {
		return nil
	}
	clone := make([]SimilarityNeighborhood, len(nbs))
	copy(clone, nbs)
	for i := range nbs {
		if nbs[i].Records != nil {
			clone[i].Records = make([]SimilarityRecord, len(nbs[i].Records))
			copy(clone[i].Records, nbs[i].Records)
		}
	}
	return clone
}
