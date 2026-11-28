package palace

// recall_query_batch.go — Gormlin-native. Stage 0's embedding capture for
// several queries at once. One automatic whiff asks recall one query per prompt
// segment; embedding them one call at a time cost two model-digest reads per
// segment on the provider's paced read route, which is most of what made a
// whiff take tens of seconds. The texts are embedded here in one batch under
// one captured profile, and each vector is validated by the same rule stage 0
// applies to a single query.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallBatchEmbedder embeds several query texts under one profile. The Store's
// embedder implements it; an embedder that does not is asked one text at a time.
type recallBatchEmbedder interface {
	embedRecallQueries(ctx context.Context, texts []string) ([][]float32, seam.PalaceEmbeddingProfile, error)
}

// embedRecallQueries returns one vector per text. A text this automatic lookup
// already embedded under its pinned profile (a one-block prose segment is its
// own segmentation block) is taken from the lookup's cache; every other text
// goes out in as few batch requests as the batch bound allows, each checked
// against the same pinned profile by generateEmbeddings.
func (e storeRecallEmbedder) embedRecallQueries(ctx context.Context, texts []string) ([][]float32, seam.PalaceEmbeddingProfile, error) {
	if e.store == nil {
		return nil, seam.PalaceEmbeddingProfile{}, projectionUnavailable("The Palace recall service has no store to embed with.", CauseProjectionUnavailable)
	}
	out := make([][]float32, len(texts))
	_, profile, pinned := pinWhiffEmbeddingProfile(ctx)
	missing := make([]int, 0, len(texts))
	for i, text := range texts {
		if entry, ok := cachedWhiffEmbeddingFor(ctx, text); ok && pinned && entry.profile == profile {
			out[i] = entry.vector
			continue
		}
		missing = append(missing, i)
	}
	for start := 0; start < len(missing); start += maxEmbeddingBatchInputs {
		chunk := missing[start:min(start+maxEmbeddingBatchInputs, len(missing))]
		inputs := make([]string, len(chunk))
		for j, i := range chunk {
			inputs[j] = texts[i]
		}
		vectors, got, err := e.store.generateEmbeddings(ctx, inputs)
		if err != nil {
			return nil, got, err
		}
		profile = got
		for j, i := range chunk {
			out[i] = vectors[j]
		}
	}
	return out, profile, nil
}

// embedWhiffQueries embeds every distinct query text of one whiff run and
// returns the valid vectors by text. Any failure returns no vectors: each page
// then runs without its dense arm and carries the degraded marker, which is
// what a failed single-query embed already produced. The failing episode is
// logged once on the same transition stage 0 uses.
func (s *RecallService) embedWhiffQueries(ctx context.Context, texts []string) (map[string][]float32, seam.PalaceEmbeddingProfile) {
	if s.embed == nil || len(texts) == 0 {
		return nil, seam.PalaceEmbeddingProfile{}
	}
	var vectors [][]float32
	var profile seam.PalaceEmbeddingProfile
	var err error
	if batch, ok := s.embed.(recallBatchEmbedder); ok {
		vectors, profile, err = batch.embedRecallQueries(ctx, texts)
	} else {
		vectors = make([][]float32, len(texts))
		for i, text := range texts {
			if vectors[i], profile, err = s.embed.EmbedRecallQuery(ctx, text); err != nil {
				break
			}
		}
	}
	if err == nil && len(vectors) != len(texts) {
		err = embeddingFailure("The recall embedder returned a different number of vectors.", "invalid_embedding_result")
	}
	out := make(map[string][]float32, len(texts))
	cause := ""
	for i := 0; err == nil && i < len(texts); i++ {
		if err, cause = validateRecallQueryEmbedding(vectors[i], profile, nil); err == nil {
			out[texts[i]] = vectors[i]
		}
	}
	if err != nil && ctx.Err() != nil {
		// The caller stopped waiting (its budget ended or it was cancelled):
		// that is not an embedding failure, and the caller reports it.
		return nil, profile
	}
	if err != nil {
		if cause == "" {
			_, cause = validateRecallQueryEmbedding(nil, profile, err)
		}
		recordQueryEmbedding(diag.UnitFrom(ctx), cause, profile, err)
		unit := diag.UnitFrom(ctx) // the whiff's: its trace and unit name the batch's caller
		s.embedFailing.Fail(s.log, slog.LevelWarn, "embed", "", "recall_degraded", append([]any{"module", string(seam.ModulePalaceRecall),
			"trace_id", unit.TraceID(), "unit_id", unit.UnitID(), "mode", RetrievalModeDegradedNoEmbedding, "arms", []string{RetrievalArmBM25F, RetrievalArmExactAnchor},
			"effect", "recall is keyword-only until embeddings return", "cause", cause,
			"queries", len(texts), "profile_revision", profile.ConfigRevision, "profile_model", profile.Model}, embedErrorAttrs(err)...)...)
		return nil, profile
	}
	recordQueryEmbedding(diag.UnitFrom(ctx), "embedded", profile, nil)
	unit := diag.UnitFrom(ctx)
	s.embedFailing.Recover(s.log, "embed", "recall_recovered", "module", string(seam.ModulePalaceRecall),
		"trace_id", unit.TraceID(), "unit_id", unit.UnitID(), "mode", "hybrid", "cause", "embedding_available")
	return out, profile
}
