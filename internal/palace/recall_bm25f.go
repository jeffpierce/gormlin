package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 4 (lexical BM25F arm):
// subject 4.0, keywords 3.0, tags 1.5, content 1.0, k1 1.2, b 0.75 ...
// IDF log1p((N-df+0.5)/(df+0.5)), keeps only candidates with a positive
// score and at least one matched field, and orders by descending score then
// ascending ID with one-based ranks.
//
// Adaptation at the type seam: the pool becomes IDs plus Memory values read
// from the View instead of a map[int64]*Memory; a candidate carries its ID
// (int64) instead of a detached *Memory pointer — the recall leaf's shared
// convention, since only recall_fusion.go's identity by ID crosses the
// candidate boundary and shaping a Memory back onto an accepted result
// happens once, after the gate, from the View the call rebuilt against.
// Nothing else changed: weights, k1, b, IDF formula and ordering are
// unchanged from the earlier implementation.

import (
	"math"
	"sort"
)

// BM25F parameters are deliberately fixed and named so that the lexical arm
// has one auditable weighting policy. Subject and keywords carry more signal
// than free-form content; tags receive an intermediate weight.
const (
	BM25FK1 = 1.2
	BM25FB  = 0.75

	BM25FSubjectWeight  = 4.0
	BM25FKeywordsWeight = 3.0
	BM25FTagsWeight     = 1.5
	BM25FContentWeight  = 1.0
)

// BM25FFieldEvidence explains one field's contribution to a lexical match.
// Terms are unique and retain query order.
type BM25FFieldEvidence struct {
	Terms        []string
	Contribution float64
}

// BM25FEvidence records the field-level provenance of a BM25F match.
// Fields is keyed by the exported FieldSubject, FieldKeywords, FieldTags, or
// FieldContent constants and contains only fields that matched at least one
// query term.
type BM25FEvidence struct {
	MatchedFields []string
	Fields        map[string]BM25FFieldEvidence
}

// DistinctTerms returns the distinct query terms matched in any field, first
// seen in MatchedFields order then query order. Nil when nothing matched.
func (e BM25FEvidence) DistinctTerms() []string {
	var terms []string
	seen := make(map[string]struct{})
	for _, field := range e.MatchedFields {
		for _, term := range e.Fields[field].Terms {
			if _, ok := seen[term]; ok {
				continue
			}
			seen[term] = struct{}{}
			terms = append(terms, term)
		}
	}
	return terms
}

// BM25FCandidate is one result from the BM25F lexical arm. Score is the raw
// BM25F score; it is intentionally not normalized against another candidate.
// Rank is one-based and follows the returned ordering, making the list ready
// for rank-based fusion.
type BM25FCandidate struct {
	ID       int64
	Score    float64
	Rank     int
	Evidence BM25FEvidence
}

// BM25FCandidates ranks the pool against query using stats built from the
// same pool. FieldStats supplies per-field term frequency, document
// frequency, and length data; pool supplies the memory values a candidate ID
// resolves against. A non-positive limit returns the complete ranked list.
//
// Each field uses standard BM25 saturation and length normalization. IDF is
// computed from the corpus document count and that field's document
// frequency, so terms rare in the corpus naturally contribute more than
// common filler. No score is scaled by the best candidate or any other local
// candidate-set value.
func BM25FCandidates(stats *FieldStats, pool map[int64]Memory, query string, limit int) []BM25FCandidate {
	if stats == nil || len(pool) == 0 {
		return nil
	}

	queryTerms := uniqueFieldStatsTerms(TokenizeFieldStats(query))
	if len(queryTerms) == 0 {
		return nil
	}

	stats.ensure()
	totalDocuments := stats.TotalDocuments()
	if totalDocuments == 0 {
		return nil
	}

	// The statistics' documents that are pool members: asked of the stats so a
	// derived FieldStats (no exported maps) answers the same set.
	ids := make([]int64, 0, len(pool))
	for id := range pool {
		if stats.hasDocument(id) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	candidates := make([]BM25FCandidate, 0, len(ids))
	for _, id := range ids {
		score, evidence := bm25FScore(stats, id, queryTerms, totalDocuments)
		if score <= 0 || len(evidence.MatchedFields) == 0 {
			continue
		}
		candidates = append(candidates, BM25FCandidate{
			ID:       id,
			Score:    score,
			Evidence: evidence,
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].ID < candidates[j].ID
	})

	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	for i := range candidates {
		candidates[i].Rank = i + 1
	}
	return candidates
}

func bm25FScore(stats *FieldStats, documentID int64, queryTerms []string, totalDocuments int) (float64, BM25FEvidence) {
	evidence := BM25FEvidence{
		Fields: make(map[string]BM25FFieldEvidence),
	}
	var score float64
	for _, field := range fieldStatsFields {
		weight := bm25FFieldWeight(field)
		if weight == 0 {
			continue
		}

		fieldScore, terms := bm25FFieldScore(stats, field, documentID, queryTerms, totalDocuments, weight)
		if len(terms) == 0 {
			continue
		}
		score += fieldScore
		evidence.MatchedFields = append(evidence.MatchedFields, field)
		evidence.Fields[field] = BM25FFieldEvidence{
			Terms:        terms,
			Contribution: fieldScore,
		}
	}
	return score, evidence
}

func bm25FFieldScore(stats *FieldStats, field string, documentID int64, queryTerms []string, totalDocuments int, weight float64) (float64, []string) {
	averageLength := stats.AverageLength(field)
	if averageLength <= 0 {
		return 0, nil
	}

	length := float64(stats.FieldLength(field, documentID))
	lengthNormalization := (1 - BM25FB) + BM25FB*(length/averageLength)
	var score float64
	var terms []string
	for _, term := range queryTerms {
		termFrequency := stats.TermFrequency(field, documentID, term)
		if termFrequency <= 0 {
			continue
		}

		documentFrequency := stats.DocumentFrequency(field, term)
		idf := bm25FIDF(totalDocuments, documentFrequency)
		if idf <= 0 {
			continue
		}

		tf := float64(termFrequency)
		saturatedTermFrequency := (BM25FK1 + 1) * tf /
			(tf + BM25FK1*lengthNormalization)
		score += weight * idf * saturatedTermFrequency
		terms = append(terms, term)
	}
	return score, terms
}

func bm25FIDF(totalDocuments, documentFrequency int) float64 {
	if totalDocuments <= 0 || documentFrequency <= 0 {
		return 0
	}
	if documentFrequency > totalDocuments {
		documentFrequency = totalDocuments
	}
	numerator := float64(totalDocuments-documentFrequency) + 0.5
	denominator := float64(documentFrequency) + 0.5
	return math.Log1p(numerator / denominator)
}

func bm25FFieldWeight(field string) float64 {
	switch field {
	case FieldSubject:
		return BM25FSubjectWeight
	case FieldKeywords:
		return BM25FKeywordsWeight
	case FieldTags:
		return BM25FTagsWeight
	case FieldContent:
		return BM25FContentWeight
	default:
		return 0
	}
}

func uniqueFieldStatsTerms(tokens []string) []string {
	seen := make(map[string]struct{}, len(tokens))
	terms := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		terms = append(terms, token)
	}
	return terms
}
