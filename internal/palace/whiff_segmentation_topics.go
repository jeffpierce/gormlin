// ported from gormlin-app internal/palace/whiff_segmentation.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from whiff_segmentation.go for the 300-line bound;
// this part carries sentence splitting, block coalescing and TextTiling.
// See whiff_segmentation.go's header for the full split rationale and
// divergences; `l2Norm`/`cosineSimilarity` become
// `whiffL2Norm`/`whiffCosineSimilarity` (whiff_vector_math.go) in
// whiffTopicRanges, as noted there.
package palace

import (
	"math"
	"strings"
	"unicode"
)

// ---------------------------------------------------------------------------
// Blocks
// ---------------------------------------------------------------------------

// whiffAbbrevs are the tokens whose trailing period does not end a
// sentence. Small on purpose: a missed split costs one over-long block, a
// wrong split costs a fabricated topic boundary, and the first is much
// cheaper.
var whiffAbbrevs = map[string]bool{
	"e.g": true, "i.e": true, "etc": true, "vs": true, "cf": true, "al": true,
	"mr": true, "mrs": true, "ms": true, "dr": true, "st": true,
	"fig": true, "no": true, "approx": true, "resp": true,
}

// splitWhiffSentences splits text into sentences.
//
// A line break is a hard boundary: bullet lists, pasted logs and paragraph
// breaks are the common shapes in an agent prompt, and treating each line
// as its own unit is right far more often than joining them would be.
// Within a line, a period/question mark/exclamation ends a sentence only
// when whitespace or the line end follows it, which keeps "engine.Set" and
// "3.5" whole.
func splitWhiffSentences(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		runes := []rune(strings.TrimSpace(line))
		if len(runes) == 0 {
			continue
		}
		start := 0
		for i := 0; i < len(runes); i++ {
			switch runes[i] {
			case '.', '!', '?':
			default:
				continue
			}
			if i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
				continue
			}
			if runes[i] == '.' && whiffAbbrevs[strings.ToLower(lastWhiffToken(string(runes[start:i])))] {
				continue
			}
			if s := strings.TrimSpace(string(runes[start : i+1])); s != "" {
				out = append(out, s)
			}
			start = i + 1
		}
		if s := strings.TrimSpace(string(runes[start:])); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// lastWhiffToken returns the trailing run of non-space characters in s —
// the token a following period would be abbreviating.
func lastWhiffToken(s string) string {
	s = strings.TrimRight(s, " \t")
	if i := strings.LastIndexAny(s, " \t"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// coalesceWhiffBlocks groups sentences into at most maxBlocks contiguous
// blocks, joining adjacent sentences into near-equal groups when there are
// more sentences than blocks.
//
// This is the one place the batch-size budget is enforced. Note what it is
// NOT: it never merges the whole prompt into one block, so the blob rule
// holds no matter how long the prompt is — a 600-sentence paste becomes 60
// blocks of ten sentences, still segmented.
func coalesceWhiffBlocks(sentences []string, maxBlocks int) []string {
	if maxBlocks < 1 || len(sentences) <= maxBlocks {
		return sentences
	}
	blocks := make([]string, 0, maxBlocks)
	for i := 0; i < maxBlocks; i++ {
		lo := i * len(sentences) / maxBlocks
		hi := (i + 1) * len(sentences) / maxBlocks
		blocks = append(blocks, strings.Join(sentences[lo:hi], " "))
	}
	return blocks
}

// ---------------------------------------------------------------------------
// TextTiling over block embeddings
// ---------------------------------------------------------------------------

// blockRange is a half-open [lo, hi) run of blocks forming one topic.
type blockRange struct{ lo, hi int }

// whiffTopicRanges runs TextTiling over the block vectors and returns the
// topic-coherent runs.
//
// THE ALGORITHM, and why each half of the rule is there:
//
//  1. GAP SCORE. For each gap between block i and i+1, average the
//     up-to-window blocks on each side and take the cosine of the two
//     means. High means the text either side of the gap is about the same
//     thing.
//
//  2. DEPTH SCORE. A low gap score is only meaningful RELATIVE to its
//     neighbours. So for each gap, walk left while the scores keep rising
//     to find the local peak, walk right likewise, and add the two drops.
//     A valley between two peaks scores high; a point on a slope scores
//     zero.
//
//  3. RELATIVE CUTOFF. Hearst's own: cut where depth exceeds
//     mean(depth) - stddev(depth)/2. Derived from this prompt's own
//     distribution, so it survives a re-tuned or re-trained embedder.
//
//  4. ABSOLUTE GUARD. A gap whose two sides score at or above
//     WhiffAdmissionThreshold() is NEVER cut, however deep the valley. If
//     the palace would call these two spans related enough to link, they
//     are not a topic change — they are one topic with a dip in it. This
//     is the only absolute similarity number in the file and it is READ
//     FROM THE CONTRACT, not written here.
//
// Fewer than two blocks, or a flat sequence, yields exactly one range:
// correct, and still not a blob, because the block count was bounded
// upstream.
func whiffTopicRanges(vecs [][]float32, window int) []blockRange {
	n := len(vecs)
	if n == 0 {
		return nil
	}
	if n < 2 {
		return []blockRange{{lo: 0, hi: n}}
	}
	if window < 1 {
		window = 1
	}

	gaps := make([]float64, n-1)
	for i := range gaps {
		lo := i + 1 - window
		if lo < 0 {
			lo = 0
		}
		hi := i + 1 + window
		if hi > n {
			hi = n
		}
		left := meanVector(vecs[lo : i+1])
		right := meanVector(vecs[i+1 : hi])
		// A zero-norm side would make cosine similarity divide 0 by 0.
		// Segment rejects empty vectors before getting here, so this is
		// belt and braces for direct callers; 0 is the honest "no
		// measurable cohesion".
		if ln := whiffL2Norm(left); ln != 0 {
			gaps[i] = whiffCosineSimilarity(left, right, ln)
		}
	}

	depths := make([]float64, len(gaps))
	for i := range gaps {
		peak := gaps[i]
		for j := i; j > 0 && gaps[j-1] >= gaps[j]; j-- {
			peak = gaps[j-1]
		}
		depth := peak - gaps[i]
		peak = gaps[i]
		for j := i; j < len(gaps)-1 && gaps[j+1] >= gaps[j]; j++ {
			peak = gaps[j+1]
		}
		depths[i] = depth + (peak - gaps[i])
	}

	var sum float64
	for _, d := range depths {
		sum += d
	}
	mean := sum / float64(len(depths))
	var variance float64
	for _, d := range depths {
		variance += (d - mean) * (d - mean)
	}
	cutoff := mean - math.Sqrt(variance/float64(len(depths)))/2

	floor := WhiffAdmissionThreshold()
	ranges := make([]blockRange, 0, 4)
	start := 0
	for i := range gaps {
		if depths[i] <= 0 || depths[i] <= cutoff || gaps[i] >= floor {
			continue
		}
		ranges = append(ranges, blockRange{lo: start, hi: i + 1})
		start = i + 1
	}
	return append(ranges, blockRange{lo: start, hi: n})
}

// meanVector returns the component-wise mean of vecs, skipping any whose
// dimension disagrees with the first. Returns nil when nothing usable is
// left.
func meanVector(vecs [][]float32) []float32 {
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil
	}
	out := make([]float32, len(vecs[0]))
	used := 0
	for _, v := range vecs {
		if len(v) != len(out) {
			continue
		}
		for i, x := range v {
			out[i] += x
		}
		used++
	}
	if used == 0 {
		return nil
	}
	inv := 1 / float32(used)
	for i := range out {
		out[i] *= inv
	}
	return out
}
