package palace

import (
	"context"
	"errors"
)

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

// supplementProjectionAttrs marks a projection-source failure the Store logs
// for the previous-turn whiff query's ctx with failure_level=supplement (w2ctx2
// review a5: 'k' went from 0 to 1 'palace projection source' WARN per turn
// against 438aa4c41). The Store never WARNs a failed read itself any more: it
// logs one INFO per database and cause, repeats at DEBUG
// (projection_unreadable.go, w2miss), and the whiff's per-database streak
// owns the WARN, which a previous-turn-only turn never feeds
// (palacecontext streakUncounted).
func supplementProjectionAttrs(ctx context.Context) []any {
	if supplementEmbedding(ctx) {
		return []any{"failure_level", "supplement"}
	}
	return nil
}

// relayedEmbeddingFailure is the own query's failure handed to the
// previous-turn query without a request of its own (palacecontext
// afterOwnEmbedder): the own query saw the outage, so no discovered_by mark.
type relayedEmbeddingFailure struct{ error }

func (r relayedEmbeddingFailure) Unwrap() error { return r.error }

// RelayedEmbeddingFailure marks err as another query's embedding outcome.
func RelayedEmbeddingFailure(err error) error {
	if err == nil {
		return nil
	}
	return relayedEmbeddingFailure{err}
}

// outageDiscoveryAttrs names the query that opened an embedder outage on the
// outage's one WARN (the shared recall episode). A short follow-up skips its
// own query, so its previous-turn query can be the first to see the outage;
// that is still the outage's one page (jeff:215, confirmed by Jeff 14:27 PT:
// embedder down = WARN, one per outage; jeff:167: never re-level to hide
// something real), and this says who saw it. No mark = the turn's own query,
// including an own-query failure relayed to the previous-turn query, which
// can reach the episode first (review d25b00e1: 14 of 1500 at -cpu 2/8).
func outageDiscoveryAttrs(ctx context.Context, err error) []any {
	var relayed relayedEmbeddingFailure
	if supplementEmbedding(ctx) && !errors.As(err, &relayed) {
		return []any{"discovered_by", "previous_turn_query"}
	}
	return nil
}
