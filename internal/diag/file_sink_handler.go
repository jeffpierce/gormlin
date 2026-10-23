package diag

import (
	"context"
	"log/slog"
)

type fileSinkHandler struct {
	sink    *FileSink
	handler slog.Handler
}

func (h *fileSinkHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.handler.Enabled(ctx, level)
}
func (h *fileSinkHandler) Handle(_ context.Context, record slog.Record) error {
	return h.sink.enqueue(h.handler, record)
}
func (h *fileSinkHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &fileSinkHandler{sink: h.sink, handler: h.handler.WithAttrs(attrs)}
}
func (h *fileSinkHandler) WithGroup(name string) slog.Handler {
	return &fileSinkHandler{sink: h.sink, handler: h.handler.WithGroup(name)}
}

// Dropped returns records discarded because the bounded queue was full.
func (s *FileSink) Dropped() uint64 { return s.dropped.Load() }

func (s *FileSink) Enabled(ctx context.Context, level slog.Level) bool {
	return s.currentHandler().Enabled(ctx, level)
}
func (s *FileSink) Handle(_ context.Context, record slog.Record) error {
	return s.enqueue(s.currentHandler(), record)
}
func (s *FileSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &fileSinkHandler{sink: s, handler: s.currentHandler().WithAttrs(attrs)}
}
func (s *FileSink) WithGroup(name string) slog.Handler {
	return &fileSinkHandler{sink: s, handler: s.currentHandler().WithGroup(name)}
}

func (s *FileSink) enqueue(handler slog.Handler, record slog.Record) error {
	event := fileSinkEvent{handler: handler, record: record.Clone()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	select {
	case s.queue <- event:
	default:
		s.dropped.Add(1)
		if !s.overflowPending {
			s.overflowPending = true
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
		s.overflowDropped++
	}
	return nil
}
