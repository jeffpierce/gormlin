package palace

// whiff_rank.go — Gormlin-native. The order whiff survivors are packed in.
//
// Before this file the pack took survivors in segment order and, inside a
// segment, in that segment's page order, so a short opening segment ("I like
// Option C.") filled the five slots before the segment that carried the topic
// was reached (gormlin_bugs:532). Now every survivor of every segment and every
// database is ranked on one key and the pack takes the top of that one list.
//
// The key is the page's fused score (recall's reciprocal-rank fusion: how high
// and on how many arms the memory ranked for that segment), times the
// segment's share of the prompt, times a mild down-rank for very long or
// report-shaped memories. On the labeled set the fused key beat the raw dense
// cosine (58.1% vs 53.5% expected-id recall at the same page size); the cosine
// band of this embedding model is too narrow (0.55-0.70) to order by alone.
// Nothing here is a floor: recall's gate and the admission rule already decided
// what qualifies; this only decides the order, so a down-ranked memory still
// surfaces when nothing better qualified.

import (
	"math"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffRankLongBytes is where the length down-rank starts. Reports, logs and
// cursors run to several KiB and match unrelated prompts on vocabulary alone.
const whiffRankLongBytes = 4096

// whiffRankReportPenalty down-ranks the memory types the bug card names as
// generic keyword-dense records (gormlin_bugs:532), never excluding them.
const whiffRankReportPenalty = 0.85

var whiffRankReportTypes = map[string]bool{"report": true, "log": true, "cursor": true,
	"session-summary": true, "session": true, "handoff": true, "checkpoint": true}

type whiffRankEvidence struct {
	segment int
	page    int
	fused   float64
	weight  float64
	penalty float64
	score   float64
	bytes   int
	mtype   string
}

// whiffRankFor scores one page item. weight is the segment's share of the
// prompt (whiffSegmentWeights).
func whiffRankFor(item seam.PalaceRecallItem, memory Memory, segment int, weight float64) whiffRankEvidence {
	rank := whiffRankEvidence{segment: segment, page: item.Rank, fused: item.Score, weight: weight,
		bytes: len(memory.Content), mtype: strings.ToLower(memory.MemoryType), penalty: 1}
	if rank.bytes > whiffRankLongBytes {
		rank.penalty *= math.Sqrt(float64(whiffRankLongBytes) / float64(rank.bytes))
	}
	if whiffRankReportTypes[rank.mtype] {
		rank.penalty *= whiffRankReportPenalty
	}
	if math.IsNaN(rank.fused) || math.IsInf(rank.fused, 0) || rank.fused < 0 {
		rank.fused = 0
	}
	rank.score = rank.fused * weight * rank.penalty
	return rank
}

// whiffSegmentWeights gives each prose segment the square root of its share
// of the longest segment's bytes, so a throwaway opening clause still counts
// but cannot outrank the clause that carries the topic. An anchor segment
// weighs 1: an identifier the person typed is never a throwaway.
func whiffSegmentWeights(segments []WhiffSegment) map[int]float64 {
	longest := 0
	for _, segment := range segments {
		longest = max(longest, len(segment.Text))
	}
	weights := make(map[int]float64, len(segments))
	for _, segment := range segments {
		weight := 1.0
		if segment.Kind == WhiffSegmentProse && longest > 0 {
			weight = math.Sqrt(float64(len(segment.Text)) / float64(longest))
		}
		weights[segment.Index] = weight
	}
	return weights
}

// noteRank keeps the best rank evidence any segment produced for one memory,
// counts the arm that qualified it, and logs it at DEBUG: ids, scores and sizes
// only, never a body.
func (r *whiffRun) noteRank(item seam.PalaceRecallItem, memory Memory, segment int, arm WhiffArm) {
	weight, ok := r.weights[segment]
	if !ok {
		weight = 1
	}
	rank := whiffRankFor(item, memory, segment, weight)
	key := whiffCandidateKey{database: item.Database, memoryID: item.Memory.ID}
	if r.ranks == nil {
		r.ranks = map[whiffCandidateKey]whiffRankEvidence{}
	}
	previous, seen := r.ranks[key]
	if !seen {
		r.budget.countArm(arm)
	}
	if !seen || rank.score > previous.score {
		r.ranks[key] = rank
	}
	r.log.Debug("whiff_candidate", "module", string(seam.ModulePalaceToolFace), "db", item.Database, "id", item.Memory.ID,
		"segment", segment, "arm", string(arm), "page_rank", rank.page, "fused", rank.fused, "segment_weight", rank.weight,
		"bytes", rank.bytes, "memory_type", rank.mtype, "penalty", rank.penalty, "rank_score", rank.score)
}

func (r *whiffRun) rankOf(c WhiffCandidate) float64 {
	return r.ranks[whiffCandidateKey{database: c.Database, memoryID: c.MemoryID}].score
}

// orderWhiffSurvivors sorts survivors by rank score, best first; ties keep
// evaluation order.
func (r *whiffRun) orderWhiffSurvivors(survivors []WhiffCandidate) {
	sort.SliceStable(survivors, func(i, j int) bool { return r.rankOf(survivors[i]) > r.rankOf(survivors[j]) })
}
