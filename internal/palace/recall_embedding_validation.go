package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// An alternate embedder must satisfy the same vector contract as the Store
// adapter before recall or its graph stage uses its advertised cohort.
func validateRecallQueryEmbedding(vector []float32, profile seam.PalaceEmbeddingProfile, err error) (error, string) {
	if err != nil {
		return err, "embedding_unavailable"
	}
	if !validEmbeddingVector(vector) || len(vector) != profile.Dimensions {
		return embeddingFailure("The recall embedder returned an invalid vector or dimensions.", "invalid_embedding_result"), "invalid_embedding_result"
	}
	return nil, ""
}
