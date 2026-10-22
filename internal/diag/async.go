package diag

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultStderrQueueCapacity bounds the records waiting for the stderr
// consumer; the same size as the file sink's queue so a burst that fits one
// fits the other.
const DefaultStderrQueueCapacity = DefaultFileSinkQueueCapacity

// ErrAsyncSinkCloseTimeout is returned by AsyncSink.Close when the consumer
// did not finish flushing before ctx ended. The usual cause is the writer
// itself being wedged: a parent process that stopped reading the pipe.
var ErrAsyncSinkCloseTimeout = errors.New("diag: async sink close timed out; writer is not draining")

// AsyncSink decouples any synchronous slog.Handler from the goroutines that
// log through it. Records are enqueued without blocking; when the bounded
// queue is full they are dropped and counted, never awaited.
//
// Why this exists (wave 4 hang, 2026-09-16/17): the stderr sink was a plain
// synchronous TextHandler on the process's stderr pipe. When the parent
// process stopped draining that pipe, the first goroutine to log blocked in
// WriteFile — on the observed run it was the shell's STA thread, on its very
// first receipt, so the window never opened and the process sat frozen for
// three hours. Diagnostics must never be the thing that stops the product
// (CLAUDE.md: a noisy module must not prevent chat, cancellation, or
// diagnostics from progressing); the file sink already had this shape, and
// stderr now has it too. The durable record is the file; stderr is the
// human-facing mirror and may lose lines under back-pressure, visibly.
type AsyncSink struct {
	inner   slog.Handler
	queue   chan asyncEvent
	mu      sync.Mutex
	closed  bool
	dropped atomic.Uint64
	worker  sync.WaitGroup
}

type asyncEvent struct {
	handler slog.Handler
	record  slog.Record
}

// asyncHandler is the derived view WithAttrs/WithGroup return: it enqueues
// onto the shared sink with the derived inner handler so attribute groups
// and prefixes are rendered by the writer, not lost at the queue.
type asyncHandler struct {
	sink    *AsyncSink
	handler slog.Handler
}

// NewAsyncSink wraps inner with a bounded queue drained by one goroutine.
// capacity must be positive; a non-positive value falls back to the default.
func NewAsyncSink(inner slog.Handler, capacity int) *AsyncSink {
	if capacity <= 0 {
		capacity = DefaultStderrQueueCapacity
	}
	s := &AsyncSink{inner: inner, queue: make(chan asyncEvent, capacity)}
	s.worker.Add(1)
	go s.consume()
	return s
}

// Dropped returns the number of records discarded because the queue was full.
func (s *AsyncSink) Dropped() uint64 { return s.dropped.Load() }

func (s *AsyncSink) Enabled(ctx context.Context, level slog.Level) bool {
	return s.inner.Enabled(ctx, level)
}

func (s *AsyncSink) Handle(_ context.Context, record slog.Record) error {
	return s.enqueue(s.inner, record)
}

func (s *AsyncSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &asyncHandler{sink: s, handler: s.inner.WithAttrs(attrs)}
}

func (s *AsyncSink) WithGroup(name string) slog.Handler {
	return &asyncHandler{sink: s, handler: s.inner.WithGroup(name)}
}

func (h *asyncHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.handler.Enabled(ctx, level)
}

func (h *asyncHandler) Handle(_ context.Context, record slog.Record) error {
	return h.sink.enqueue(h.handler, record)
}

func (h *asyncHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &asyncHandler{sink: h.sink, handler: h.handler.WithAttrs(attrs)}
}

func (h *asyncHandler) WithGroup(name string) slog.Handler {
	return &asyncHandler{sink: h.sink, handler: h.handler.WithGroup(name)}
}

// enqueue never blocks the caller. A full queue drops the record and counts
// it; a closed sink discards silently because the process is already exiting.
func (s *AsyncSink) enqueue(handler slog.Handler, record slog.Record) error {
	event := asyncEvent{handler: handler, record: record.Clone()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	select {
	case s.queue <- event:
	default:
		s.dropped.Add(1)
	}
	return nil
}

func (s *AsyncSink) consume() {
	defer s.worker.Done()
	for event := range s.queue {
		if event.handler == nil {
			continue
		}
		// A write error here has nowhere better to go: the writer IS the
		// error channel. It is deliberately not retried and not fatal.
		_ = event.handler.Handle(context.Background(), event.record)
	}
}

// Close stops admission and waits for the consumer to flush what was already
// queued, or for ctx to end — whichever comes first. A wedged writer (the
// exact failure this sink exists for) must not turn exit into a hang, so the
// timeout path returns ErrAsyncSinkCloseTimeout and abandons the goroutine to
// process exit.
func (s *AsyncSink) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.worker.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ErrAsyncSinkCloseTimeout
	}
}

// CloseWithin is Close with a plain duration for callers that have no ctx.
func (s *AsyncSink) CloseWithin(d time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return s.Close(ctx)
}
