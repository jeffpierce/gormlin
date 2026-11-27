package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type capturedEmbeddingKey struct{}
type embeddingTraceKey struct{}
type embeddingTrace struct {
	seam.PalaceEmbedRequest
	sourceUpdatedAt string
}
type indexRunTraceKey struct{}

func withIndexRunTrace(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, indexRunTraceKey{}, runID)
}

func embeddingTraceArgs(ctx context.Context) []any {
	in, _ := ctx.Value(embeddingTraceKey{}).(embeddingTrace)
	runID, _ := ctx.Value(indexRunTraceKey{}).(string)
	return []any{"run_id", runID, "command_id", in.CommandID, "database", in.Database,
		"memory_id", in.MemoryID, "source_updated_at", in.sourceUpdatedAt}
}

type capturedEmbedding struct {
	config  EmbeddingConfig
	profile *seam.PalaceEmbeddingProfile
}

// The maintenance owner captures values, never a mutable live-config pointer.
func withCapturedEmbedding(ctx context.Context, cfg EmbeddingConfig, profile *seam.PalaceEmbeddingProfile) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	capture := capturedEmbedding{config: cfg}
	if profile != nil {
		copy := *profile
		capture.profile = &copy
	}
	return context.WithValue(ctx, capturedEmbeddingKey{}, capture)
}

func (s *Store) captureIndexProfile(ctx context.Context) (EmbeddingConfig, seam.PalaceEmbeddingProfile, error) {
	cfg, _, err := s.embeddingRuntime(ctx)
	if err != nil {
		return cfg, seam.PalaceEmbeddingProfile{}, embeddingFailure("Palace embedding configuration is unavailable.", "config_unavailable")
	}
	_, profile, err := s.generateEmbedding(withCapturedEmbedding(ctx, cfg, nil), "Palace embedding profile")
	return cfg, profile, err
}

// capturedProfileFrom returns the profile an index worker was started with. Every
// embed under that run carries it, so no per-request model observation is needed.
func capturedProfileFrom(ctx context.Context) (seam.PalaceEmbeddingProfile, bool) {
	capture, ok := ctx.Value(capturedEmbeddingKey{}).(capturedEmbedding)
	if !ok || capture.profile == nil {
		return seam.PalaceEmbeddingProfile{}, false
	}
	return *capture.profile, true
}
