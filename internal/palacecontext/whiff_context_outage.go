package palacecontext

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// The previous-turn query must not add a WARN of its own to a turn (w2ctx
// review C2, jeff:215; Jeff 14:27 PT: embedder down = one WARN per outage).
// With the embedder unreachable, adedb8f64's second query made a second
// failing embedding request and a second degraded whiff unit on every turn
// that had a previous turn: 104 'palace embedding request' and 104 'unit.end'
// WARNs over the 86 eval cases against the base's 86 each. So, when the turn
// runs both queries:
//   - the previous-turn query's embedder waits for the own query's first
//     embedding outcome and, when that failed, fails the same way without
//     calling the embedder (no second request, no second WARN); when it
//     succeeded the call goes through. The Store serialises embedding
//     requests anyway (its embedding gate), so the wait costs little;
//   - the previous-turn pipeline's own WARN lines are written at INFO: the
//     own query's lines already carry the turn's warning, and the
//     previous-turn outcome is on the whiff receipt (context_degraded_cause).
// And whatever the own query did (embedded, was gated as a control word like
// 'Go ahead.', or never ran for '1'), the previous-turn query never adds a
// WARN (w2ctx2 review C2 residual: 'Go ahead.' logged 1 WARN per turn and
// '1' 3, where 438aa4c41 logged 0):
//   - its Store embedding requests carry palace.WithSupplementEmbedding, so a
//     failed one is written at INFO with failure_level=supplement (the Store
//     logs it with its own logger, which warnAsInfo cannot reach);
//   - its pipeline always logs through warnAsInfo;
//   - its degradation never fails the turn (no 'palace automatic context
//     degraded' WARN): it is reported on the whiff receipt, the prepared
//     line (previous_turn_degraded_cause) and to the model
//     (previous_turn_whiff_status degraded, previous_turn_whiff_cause
//     <cause>, in the room the own envelope leaves; whiff_turn.go).

// ownEmbedOutcome is the own query's first embedding outcome, settled once:
// by its first embedding call, or with nil when its run ends without one.
type ownEmbedOutcome struct {
	once sync.Once
	done chan struct{}
	err  error
}

func newOwnEmbedOutcome() *ownEmbedOutcome { return &ownEmbedOutcome{done: make(chan struct{})} }

func (o *ownEmbedOutcome) settle(err error) {
	o.once.Do(func() { o.err = err; close(o.done) })
}

// ownEmbedder reports the own query's embedding outcome.
type ownEmbedder struct {
	palace.Embedder
	outcome *ownEmbedOutcome
}

func (e ownEmbedder) Embed(text string) ([]float32, error) {
	vector, err := e.Embedder.Embed(text)
	e.outcome.settle(err)
	return vector, err
}

func (e ownEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	vectors, err := e.Embedder.EmbedBatch(ctx, texts)
	e.outcome.settle(err)
	return vectors, err
}

// afterOwnEmbedder is the previous-turn query's embedder: it calls through
// only once the own query's embedding succeeded (or never ran).
type afterOwnEmbedder struct {
	palace.Embedder
	outcome *ownEmbedOutcome
}

func (e afterOwnEmbedder) wait(ctx context.Context) error {
	select {
	case <-e.outcome.done:
		return palace.RelayedEmbeddingFailure(e.outcome.err)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e afterOwnEmbedder) Embed(text string) ([]float32, error) {
	if err := e.wait(context.Background()); err != nil {
		return nil, err
	}
	return e.Embedder.Embed(text)
}

func (e afterOwnEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := e.wait(ctx); err != nil {
		return nil, err
	}
	return e.Embedder.EmbedBatch(ctx, texts)
}

// warnAsInfo writes WARN records at INFO and leaves every other level as is.
type warnAsInfo struct{ slog.Handler }

func (h warnAsInfo) Enabled(ctx context.Context, level slog.Level) bool {
	return h.Handler.Enabled(ctx, demoteWarn(level))
}

func (h warnAsInfo) Handle(ctx context.Context, record slog.Record) error {
	record.Level = demoteWarn(record.Level)
	return h.Handler.Handle(ctx, record)
}

func (h warnAsInfo) WithAttrs(attrs []slog.Attr) slog.Handler {
	return warnAsInfo{h.Handler.WithAttrs(attrs)}
}

func (h warnAsInfo) WithGroup(name string) slog.Handler { return warnAsInfo{h.Handler.WithGroup(name)} }

func demoteWarn(level slog.Level) slog.Level {
	if level >= slog.LevelWarn && level < slog.LevelError {
		return slog.LevelInfo
	}
	return level
}
