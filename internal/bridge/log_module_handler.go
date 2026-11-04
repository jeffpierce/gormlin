package bridge

import (
	"context"
	"log/slog"
)

// moduleLogHandler carries a request's bound module and correlation_id so that a
// route which logs under its own module (ui.events, poll, webmcp...) replaces
// the router's "bridge" instead of printing a second module= on the same line.
// A logfmt reader must see exactly one value per key.
type moduleLogHandler struct {
	inner  slog.Handler
	module string
	corr   string
}

func newRouteLogger(base *slog.Logger, module, corr string) *slog.Logger {
	return slog.New(&moduleLogHandler{inner: base.Handler(), module: module, corr: corr})
}

func (h *moduleLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *moduleLogHandler) Handle(ctx context.Context, rec slog.Record) error {
	module, corr := h.module, h.corr
	rest := make([]slog.Attr, 0, rec.NumAttrs())
	rec.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "module":
			module = a.Value.String()
		case "correlation_id":
			corr = a.Value.String()
		default:
			rest = append(rest, a)
		}
		return true
	})
	out := slog.NewRecord(rec.Time, rec.Level, rec.Message, rec.PC)
	out.AddAttrs(slog.String("module", module), slog.String("correlation_id", corr))
	out.AddAttrs(rest...)
	return h.inner.Handle(ctx, out)
}

// WithAttrs lifts module and correlation_id out of a derived logger's bound
// attributes (uiLog := log.With("module", ...)) so they replace, not repeat.
func (h *moduleLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	rest := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		switch a.Key {
		case "module":
			next.module = a.Value.String()
		case "correlation_id":
			next.corr = a.Value.String()
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) > 0 {
		next.inner = h.inner.WithAttrs(rest)
	}
	return &next
}

func (h *moduleLogHandler) WithGroup(name string) slog.Handler {
	next := *h
	next.inner = h.inner.WithGroup(name)
	return &next
}
