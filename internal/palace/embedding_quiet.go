package palace

import "context"

// quietEmbeddingFailureKey marks a context whose embedding failures are a
// supplement's, not the turn's: generateEmbeddings logs such a failure at
// INFO instead of WARN, with failure_level=supplement on the line.
type quietEmbeddingFailureKey struct{}

// WithSupplementEmbedding marks ctx for the previous-turn whiff query, which
// only adds to a turn (w2ctx2 review C2; jeff:215, Jeff 14:27 PT: embedder
// down = one WARN per outage). Its failed embedding request is written at INFO
// so it never adds a WARN to a turn; the turn's degradation is still reported
// on its whiff receipt, prepared line and model-facing status.
func WithSupplementEmbedding(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, quietEmbeddingFailureKey{}, true)
}

func supplementEmbedding(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	quiet, _ := ctx.Value(quietEmbeddingFailureKey{}).(bool)
	return quiet
}

// supplementProjectionLevel is the level of a projection-source failure the
// Store logs for a caller: a supplement's (the previous-turn whiff query's
// ctx) WARN becomes INFO with failure_level=supplement, so one unreadable
// database adds no WARN per follow-up turn (w2ctx2 review a5: 'k' went from 0
// to 1 'palace projection source' WARN per turn against 438aa4c41). Database,
// operation and cause stay on the line; every other caller keeps its level.
func supplementProjectionLevel(ctx context.Context, level string) (string, []any) {
	if level == "warn" && supplementEmbedding(ctx) {
		return "info", []any{"failure_level", "supplement"}
	}
	return level, nil
}
