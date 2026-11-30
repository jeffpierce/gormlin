package palace

// whiff_query_vectors.go — Gormlin-native. How one whiff run gets a query
// vector for every segment from one embedding request.
//
// Each embedding request, with the embedding model's keep-alive at its default
// of zero, may load the model. So the run asks once: the prompt's exact anchors ride
// on the segmentation batch (whiffAnchorBatch), a prose segment's query vector
// is the one segmentation already produced for it (its own block's vector, or
// for a segment of several blocks the mean of theirs, which is the earlier
// implementation's rule), and only a query with no vector left, such as the
// anchors of a prompt that has no prose, goes to recall's own query batch.

import (
	"context"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffAnchorBatch hands the segmenter its block vectors and keeps the anchor
// vectors embedded in the same request. When blocks and anchors together would
// pass the batch bound, the anchors are left for recall's query batch.
type whiffAnchorBatch struct {
	inner   Embedder
	anchors []string
	vectors map[string][]float32
	failed  bool // the run's embedding request failed; asking again would fail the same way
}

func (b *whiffAnchorBatch) Embed(text string) ([]float32, error) { return b.inner.Embed(text) }

func (b *whiffAnchorBatch) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	extra := b.anchors
	if len(texts)+len(extra) > maxEmbeddingBatchInputs {
		extra = nil
	}
	all := append(append(make([]string, 0, len(texts)+len(extra)), texts...), extra...)
	vectors, err := b.inner.EmbedBatch(ctx, all)
	if err != nil || len(vectors) != len(all) {
		b.failed = true
		return vectors, err
	}
	for i, anchor := range extra {
		b.vectors[anchor] = vectors[len(texts)+i]
	}
	return vectors[:len(texts)], nil
}

// runSegmenter is the run's segmenter and the anchor batch riding on it. A
// caller-supplied Segmenter or a missing embedder gets no anchor batch.
func (p *WhiffPipeline) runSegmenter(prompt string) (*WhiffSegmenter, *whiffAnchorBatch) {
	if p.Segmenter != nil || p.embedder == nil {
		return p.segmenter(), nil
	}
	anchors, _ := extractWhiffAnchors(prompt)
	batch := &whiffAnchorBatch{inner: p.embedder, anchors: anchors, vectors: map[string][]float32{}}
	return NewWhiffSegmenter(batch), batch
}

// whiffQueryVectors returns a vector for every query it can, keyed by query
// text, under the profile the run's embedding request pinned. A segment vector
// is used only when the run pinned a profile (the Store's embedder did the
// embedding) and the vector fits it; every other query is embedded by recall
// in one batch, unless the run's own request already failed, in which case
// those queries run without the dense arm and their pages say so.
func whiffQueryVectors(ctx context.Context, pinned whiffPinnedRecall, queries []WhiffSegment,
	anchors *whiffAnchorBatch) (map[string][]float32, seam.PalaceEmbeddingProfile) {
	_, profile, ok := pinWhiffEmbeddingProfile(ctx)
	out := make(map[string][]float32, len(queries))
	missing := make([]string, 0, len(queries))
	for _, segment := range queries {
		query := whiffRecallQuery(segment.Text)
		if _, done := out[query]; done || slices.Contains(missing, query) {
			continue
		}
		vector := segment.Vector
		if segment.Kind == WhiffSegmentAnchor && anchors != nil {
			vector = anchors.vectors[segment.Text]
		}
		if ok && len(vector) == profile.Dimensions && validEmbeddingVector(vector) {
			out[query] = vector
			continue
		}
		missing = append(missing, query)
	}
	if len(missing) == 0 || (anchors != nil && anchors.failed) {
		return out, profile
	}
	embedded, got := pinned.embedWhiffQueries(ctx, missing)
	if !ok {
		profile = got
	}
	for query, vector := range embedded {
		// A fallback vector is paired with the run's profile only if it fits
		// it: the fallback request reports its own profile (got), and a vector
		// of another size or model would be scored against the wrong cohort.
		// A query left without a vector still runs its lexical and exact-anchor
		// arms (recallOnViews with no vector).
		if len(vector) == profile.Dimensions && validEmbeddingVector(vector) && sameEmbeddingModel(got.Model, profile.Model) {
			out[query] = vector
		}
	}
	return out, profile
}
