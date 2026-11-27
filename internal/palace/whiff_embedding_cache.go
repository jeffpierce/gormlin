package palace

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	whiffEmbeddingCacheEntries = maxEmbeddingBatchInputs
	whiffEmbeddingCacheBytes   = 16 << 20
)

type whiffEmbeddingCacheKey struct{}

type cachedWhiffEmbedding struct {
	config  EmbeddingConfig
	profile seam.PalaceEmbeddingProfile
	vector  []float32
	bytes   int
	stored  time.Time
}

type whiffEmbeddingCache struct {
	mu      sync.Mutex
	entries map[string]cachedWhiffEmbedding
	bytes   int
	config  EmbeddingConfig
	profile seam.PalaceEmbeddingProfile
	pinned  bool
}

// withWhiffEmbeddingCache creates one bounded cache for one eligible automatic
// lookup. It is carried only by that Run's context and dies with the lookup.
func withWhiffEmbeddingCache(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, whiffEmbeddingCacheKey{}, &whiffEmbeddingCache{
		entries: make(map[string]cachedWhiffEmbedding),
	})
}

func whiffCacheFrom(ctx context.Context) *whiffEmbeddingCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(whiffEmbeddingCacheKey{}).(*whiffEmbeddingCache)
	return cache
}

func pinWhiffEmbeddingProfile(ctx context.Context) (EmbeddingConfig, seam.PalaceEmbeddingProfile, bool) {
	cache := whiffCacheFrom(ctx)
	if cache == nil {
		return EmbeddingConfig{}, seam.PalaceEmbeddingProfile{}, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.config, cache.profile, cache.pinned
}

func rememberWhiffEmbeddings(ctx context.Context, inputs []string, vectors [][]float32,
	config EmbeddingConfig, profile seam.PalaceEmbeddingProfile) {
	cache := whiffCacheFrom(ctx)
	if cache == nil || ctx.Err() != nil || len(inputs) == 0 || len(inputs) != len(vectors) {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.pinned {
		cache.config, cache.profile, cache.pinned = config, profile, true
	} else if !sameEmbeddingSource(cache.config, config) || cache.profile.InputScheme != profile.InputScheme ||
		cache.profile.Dimensions != profile.Dimensions || !sameEmbeddingModel(cache.profile.Model, profile.Model) {
		return
	}
	for i, input := range inputs {
		cost := len(input) + len(vectors[i])*4
		old, exists := cache.entries[input]
		if exists {
			cache.bytes -= old.bytes
		} else if len(cache.entries) >= whiffEmbeddingCacheEntries {
			continue
		}
		if cost > whiffEmbeddingCacheBytes || cache.bytes+cost > whiffEmbeddingCacheBytes {
			if exists {
				delete(cache.entries, input)
			}
			continue
		}
		copy := append([]float32(nil), vectors[i]...)
		cache.entries[input] = cachedWhiffEmbedding{config: config, profile: profile,
			vector: copy, bytes: cost, stored: time.Now()}
		cache.bytes += cost
	}
}

func cachedWhiffEmbeddingFor(ctx context.Context, input string) (cachedWhiffEmbedding, bool) {
	cache := whiffCacheFrom(ctx)
	if cache == nil {
		return cachedWhiffEmbedding{}, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[input]
	if !ok {
		return cachedWhiffEmbedding{}, false
	}
	entry.vector = append([]float32(nil), entry.vector...)
	return entry, true
}
