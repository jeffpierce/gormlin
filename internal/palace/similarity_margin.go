package palace

// Provenance: ported from gormlin-app internal/palace/similarity_margin.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Ref type only
// (SimilarityRecord.Target is now a bare int64,
// similarity_types.go): margins are still computed before admission
// filtering, the final record is still measured against Threshold, and a
// non-positive Margin floor is still a no-op (palace-similarity.v1.md,
// "Algorithm and determinism").

// ComputeSimilarityMargins returns a detached copy of records with each
// record's score gap to the next-ranked record. The input must already be in
// score-descending order. The final record has no next neighbor, so its
// margin is measured against the policy threshold.
//
// Margins are computed before any admission filtering. In particular, a
// record's margin is not recomputed after a neighboring record is rejected.
func ComputeSimilarityMargins(records []SimilarityRecord, policy SimilarityPolicy) []SimilarityRecord {
	if len(records) == 0 {
		return nil
	}

	withMargins := make([]SimilarityRecord, len(records))
	copy(withMargins, records)
	for i := range withMargins {
		if i+1 < len(withMargins) {
			withMargins[i].Margin = withMargins[i].Score - withMargins[i+1].Score
			continue
		}
		withMargins[i].Margin = withMargins[i].Score - policy.Threshold
	}
	return withMargins
}

// SimilarityMarginAdmitted reports whether a computed margin clears the
// policy's admission floor. A non-positive floor is deliberately a no-op: it
// admits every candidate, including the zero-value SimilarityPolicy.
func SimilarityMarginAdmitted(margin float64, policy SimilarityPolicy) bool {
	return policy.Margin <= 0 || margin >= policy.Margin
}

// ApplySimilarityMarginPolicy computes margins and returns the admitted
// records in their original score-descending order. The input is not
// modified. The caller supplies a sorted candidate list; this function does
// not reorder it or recompute margins after filtering.
func ApplySimilarityMarginPolicy(records []SimilarityRecord, policy SimilarityPolicy) []SimilarityRecord {
	withMargins := ComputeSimilarityMargins(records, policy)
	if len(withMargins) == 0 {
		return nil
	}

	admitted := make([]SimilarityRecord, 0, len(withMargins))
	for _, record := range withMargins {
		if SimilarityMarginAdmitted(record.Margin, policy) {
			admitted = append(admitted, record)
		}
	}
	if len(admitted) == 0 {
		return nil
	}
	return admitted
}
