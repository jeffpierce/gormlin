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
// A turn whose only query is the previous turn's ('Fix it.' too short, ...)
// keeps the ordinary embedder and levels: it is then the turn's one query.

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
		return e.outcome.err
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
