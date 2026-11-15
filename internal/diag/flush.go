package diag

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Flush outcomes. A caller logs a failure and proceeds; a flush never blocks
// past its bound, because diagnostics must not stop the product.
var (
	// ErrFlushUnsupported means no durable sink sits behind the handler (tests,
	// or a handler that is not the diag fan-out).
	ErrFlushUnsupported = errors.New("diag: no durable sink behind this handler supports flush")
	// ErrFlushQueueFull means the bounded file queue had no room for the
	// marker. Earlier records may themselves have been dropped and counted.
	ErrFlushQueueFull = errors.New("diag: file sink queue full; flush marker not admitted")
	// ErrFlushTimeout means the consumer did not reach the marker in time.
	ErrFlushTimeout = errors.New("diag: file sink did not reach the flush marker before the deadline")
	// ErrFlushNoSink means the file sink slot is empty (closed at shutdown).
	ErrFlushNoSink = errors.New("diag: no active file sink")
)

var errFileSinkClosed = errors.New("diag: file sink closed")

// Flusher is implemented by handlers that can prove records they admitted
// earlier have reached durable storage.
type Flusher interface {
	FlushBefore(ctx context.Context, timeout time.Duration) error
}

// FlushBefore waits, bounded by timeout and ctx, until every record h admitted
// before this call has been written by each durable sink behind h. Known earlier
// failed writes or queue rejections remain an error even after IO recovers. The file
// sink writes each record with one unbuffered os.File.Write, so a flushed
// record survives a crash of this process (not a power loss).
func FlushBefore(ctx context.Context, h slog.Handler, timeout time.Duration) error {
	if f, ok := h.(Flusher); ok {
		return f.FlushBefore(ctx, timeout)
	}
	return ErrFlushUnsupported
}

// FlushBefore flushes every sink in this fan-out that supports it (the file
// sink slot). The stderr mirror is deliberately not awaited: it may be a pipe
// nobody drains.
func (h *Handler) FlushBefore(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	supported := false
	var firstErr error
	for _, sink := range h.next {
		f, ok := sink.(Flusher)
		if !ok {
			continue
		}
		supported = true
		if err := f.FlushBefore(ctx, time.Until(deadline)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if !supported {
		return ErrFlushUnsupported
	}
	return firstErr
}

func (h *fileSinkView) FlushBefore(ctx context.Context, timeout time.Duration) error {
	return h.slot.FlushBefore(ctx, timeout)
}

// FlushBefore goes through the slot so a concurrent Swap cannot skip it: a
// retiring generation is drained first, and a generation closed between the
// slot read and the marker enqueue is awaited until its own drain completes.
func (s *FileSinkSlot) FlushBefore(ctx context.Context, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		return ErrFlushTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	s.mu.RLock()
	active, retiring, prior := s.sink, s.retiring, s.flushErr
	s.mu.RUnlock()
	if retiring != nil {
		if err := waitFlush(ctx, timer, retiring.done); err != nil {
			return err
		}
	}
	if retiring != nil {
		prior = firstError(prior, retiring.flushError())
	}
	if active == nil {
		return firstError(prior, ErrFlushNoSink)
	}
	ack, err := active.enqueueMarker()
	if errors.Is(err, errFileSinkClosed) {
		if err := waitFlush(ctx, timer, active.done); err != nil {
			return err
		}
		return firstError(prior, active.flushError())
	}
	if err != nil {
		return err
	}
	select {
	case err := <-ack:
		return firstError(prior, err)
	case <-timer.C:
		return ErrFlushTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enqueueMarker never blocks: a full queue is reported, not waited on.
func (s *FileSink) enqueueMarker() (<-chan error, error) {
	ack := make(chan error, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errFileSinkClosed
	}
	select {
	case s.queue <- fileSinkEvent{ack: ack}:
		return ack, nil
	default:
		return nil, ErrFlushQueueFull
	}
}

func waitFlush(ctx context.Context, timer *time.Timer, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-timer.C:
		return ErrFlushTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
}

var _ Flusher = (*Handler)(nil)
var _ Flusher = (*FileSinkSlot)(nil)
var _ Flusher = (*fileSinkView)(nil)
