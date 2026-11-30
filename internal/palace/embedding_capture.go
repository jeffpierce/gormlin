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

// configuredEmbeddingProfile is the profile an index run or similarity rebuild
// starts under: the configured model name and input scheme, with no dimensions
// and no digest. Nothing is embedded to learn it and nothing is read from
// /api/tags or /api/show (jeff 2026-11-27 14:58). The first real embedding of an
// index run fills its dimensions in (index_worker.go).
func (s *Store) configuredEmbeddingProfile(ctx context.Context) (EmbeddingConfig, seam.PalaceEmbeddingProfile, error) {
	cfg, _, err := s.embeddingRuntime(ctx)
	if err != nil {
		// A Stop of a preparing Start cancels this read; the caller sees that stop
		// (embedding_cancelled), not a configuration fault.
		return cfg, seam.PalaceEmbeddingProfile{}, embeddingConfigReadFailure(ctx, err, "Palace embedding configuration is unavailable.")
	}
	return cfg, seam.PalaceEmbeddingProfile{ConfigRevision: cfg.Revision, Model: cfg.Model, InputScheme: embeddingInputScheme}, nil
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
