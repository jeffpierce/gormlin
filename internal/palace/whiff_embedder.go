// Gormlin-native; nothing ported.
// reference only: the earlier implementation's engine core (the Embedder
// interface it declared on its Engine core)
//
// whiff_embedder.go — the one adapter from the Store's configured embedding path
// to the Embedder interface whiff_segmentation.go declares for the whiff
// segmenter and the redundancy gate's optional semantic arm.
//
// It exists because the earlier embedder was a field on the Engine
// (Engine.SetEmbedder / Engine.WhiffSegmenter), and Gormlin has no Engine: the Store
// owns the embedding configuration and generateEmbedding is its one call. This
// file is declared here rather than in store.go for the same reason
// NewStoreRecallEmbedder is declared in recall.go — store.go belongs to the
// Store owner and this adapter adds no Store method.
//
// Single and batched inputs both pass through the Store's one captured profile
// and request gate. Batches map Ollama's ordered array
// response back to the segmenter without exposing vectors across the seam.
package palace

import "context"

// storeWhiffEmbedder adapts a Store to Embedder. A nil Store is legal and
// reports an error on every call, which segmentation reads as a dead embedder
// and degrades to anchors.
type storeWhiffEmbedder struct {
	store *Store
	// supplement marks every request as the previous-turn query's
	// (WithSupplementEmbedding): a failure is logged at INFO, not WARN.
	supplement bool
}

var _ Embedder = storeWhiffEmbedder{}

// NewStoreWhiffEmbedder returns the whiff segmenter's embedder over store's
// configured embedding path. A nil store yields an embedder that always fails,
// so a caller that has no Palace store still gets anchors rather than a panic.
func NewStoreWhiffEmbedder(store *Store) Embedder { return storeWhiffEmbedder{store: store} }

// NewStoreSupplementWhiffEmbedder is NewStoreWhiffEmbedder for a query that
// only adds to a turn (the previous-turn whiff): its failed requests are
// written at INFO, including the uncontexted Embed calls.
func NewStoreSupplementWhiffEmbedder(store *Store) Embedder {
	return storeWhiffEmbedder{store: store, supplement: true}
}

func (e storeWhiffEmbedder) mark(ctx context.Context) context.Context {
	if e.supplement {
		return WithSupplementEmbedding(ctx)
	}
	return ctx
}

// Embed embeds one text. The interface carries no context — it was declared for
// a per-text call on the earlier Engine — so this uses a background context and
// relies on the embedding HTTP path's own configured timeout for its bound.
// EmbedBatch below is the context-carrying entry point segmentation actually
// uses, so the uncontexted form is not the hot path.
func (e storeWhiffEmbedder) Embed(text string) ([]float32, error) {
	return e.embed(e.mark(context.Background()), text)
}

// EmbedBatch sends the bounded prompt's texts in one Store-owned Ollama request.
// A partial or malformed response rejects the whole batch so segmentation
// degrades to anchors instead of presenting incomplete prose segments.
func (e storeWhiffEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if e.store == nil {
		return nil, projectionUnavailable("The whiff segmenter has no Palace store to embed with.", CauseProjectionUnavailable)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	vectors, _, err := e.store.generateEmbeddings(e.mark(ctx), texts)
	return vectors, err
}

// embed is the one call both entry points make. The pinned embedding profile
// generateEmbedding also returns is deliberately dropped here: the segmenter
// compares vectors within one prompt and never across cohorts, and the cohort
// identity a candidate is scored under is recall's own (it pins the profile at
// its stage 0), so carrying a second copy of it through this adapter would give
// two owners for one fact.
func (e storeWhiffEmbedder) embed(ctx context.Context, text string) ([]float32, error) {
	if e.store == nil {
		return nil, projectionUnavailable("The whiff segmenter has no Palace store to embed with.", CauseProjectionUnavailable)
	}
	vector, _, err := e.store.generateEmbedding(ctx, text)
	return vector, err
}
