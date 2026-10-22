package diag

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultFileSinkQueueCapacity is the bounded queue size (4096 records); a
// noisy module cannot starve the rest of the process.
const DefaultFileSinkQueueCapacity = 4096
const (
	fileSinkMode     = 0o600
	fileSinkOverflow = "diag.file_sink_overflow"
)

// NewStderrSink returns a synchronous, human-readable slog handler. The standard
// text handler emits time, level, message, and attrs, including module.
func NewStderrSink(w io.Writer) slog.Handler {
	if w == nil {
		w = io.Discard
	}
	return slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
}

// FileSink is an asynchronous, bounded text or JSON-lines slog handler. maxBytes is
// the active-file rotation threshold and maxFiles is the number of retained
// rotated files (path.1 through path.N); maxFiles may be zero to retain no rotated files.
// Both values are explicit because deployment policy owns log retention. The
// in-memory queue always has
// DefaultFileSinkQueueCapacity (4096) entries.
type FileSink struct {
	path            string
	maxBytes        int64
	maxFiles        int
	queue           chan fileSinkEvent
	wake            chan struct{}
	handler         slog.Handler
	format          string
	handlerMu       sync.RWMutex
	file            *os.File
	bytes           int64
	mu              sync.Mutex
	closed          bool
	overflowPending bool
	overflowDropped uint64
	dropped         atomic.Uint64
	worker          sync.WaitGroup
	done            chan struct{} // closed when the consumer has exited
	errMu           sync.Mutex
	err             error
}

// fileSinkEvent is a record, or (ack non-nil) a flush marker the consumer
// acknowledges after writing every record queued before it.
type fileSinkEvent struct {
	handler slog.Handler
	record  slog.Record
	ack     chan struct{}
}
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

// NewFileSink opens path and starts the single JSON-writing consumer.
func NewFileSink(path string, maxBytes int64, maxFiles int) (*FileSink, error) {
	return NewFormattedFileSink(path, "json", maxBytes, maxFiles)
}

// NewFormattedFileSink prepares an asynchronous rotating file sink in text or
// JSON-lines format. The caller may publish it only after construction succeeds.
func NewFormattedFileSink(path, format string, maxBytes int64, maxFiles int) (*FileSink, error) {
	if path == "" {
		return nil, errors.New("diag: file sink path is empty")
	}
	if format != "json" && format != "text" {
		return nil, fmt.Errorf("diag: unsupported file sink format %q", format)
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("diag: maxBytes must be positive, got %d", maxBytes)
	}
	if maxFiles < 0 {
		return nil, fmt.Errorf("diag: maxFiles must not be negative, got %d", maxFiles)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileSinkMode)
	if err != nil {
		return nil, fmt.Errorf("diag: open log file: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("diag: stat log file: %w", err)
	}
	sink := &FileSink{
		path:     path,
		maxBytes: maxBytes,
		maxFiles: maxFiles,
		queue:    make(chan fileSinkEvent, DefaultFileSinkQueueCapacity),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
		file:     file,
		bytes:    info.Size(),
	}
	sink.setFormat(format)
	if sink.bytes > sink.maxBytes {
		if err := sink.rotate(); err != nil {
			if sink.file != nil {
				_ = sink.file.Close()
			}
			return nil, fmt.Errorf("diag: rotate existing log file: %w", err)
		}
	}
	sink.worker.Add(1)
	go sink.consume()
	return sink, nil
}

// setFormat changes encoding for subsequently admitted events. Queued events
// retain their captured handler, and the single consumer preserves their order.
func (s *FileSink) setFormat(format string) {
	writer := fileSinkWriter{sink: s}
	options := &slog.HandlerOptions{Level: slog.LevelDebug}
	s.handlerMu.Lock()
	defer s.handlerMu.Unlock()
	if format == "text" {
		s.handler = slog.NewTextHandler(writer, options)
	} else {
		s.handler = slog.NewJSONHandler(writer, options)
	}
	s.format = format
}
func (s *FileSink) currentHandler() slog.Handler {
	s.handlerMu.RLock()
	defer s.handlerMu.RUnlock()
	return s.handler
}

// Dropped returns records discarded because the bounded queue was full.
func (s *FileSink) Dropped() uint64 {
	return s.dropped.Load()
}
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
func (s *FileSink) consume() {
	defer s.worker.Done()
	defer close(s.done)
	for {
		select {
		case event, ok := <-s.queue:
			if !ok {
				s.writePendingOverflow()
				if s.file != nil {
					if err := s.file.Close(); err != nil {
						s.noteError(fmt.Errorf("diag: close log file: %w", err))
					}
					s.file = nil
				}
				return
			}
			s.writePendingOverflow()
			if event.ack != nil {
				close(event.ack)
				continue
			}
			s.writeEvent(event)
		case <-s.wake:
		}
	}
}
func (s *FileSink) writeEvent(event fileSinkEvent) {
	if event.handler != nil {
		if err := event.handler.Handle(context.Background(), event.record); err != nil {
			s.noteError(fmt.Errorf("diag: write log record: %w", err))
		}
	}
	s.rotateIfNeeded()
}
func (s *FileSink) writePendingOverflow() {
	if dropped := s.takePendingOverflow(); dropped != 0 {
		s.writeOverflowWarning(dropped)
		s.rotateIfNeeded()
	}
}
func (s *FileSink) writeOverflowWarning(dropped uint64) {
	record := slog.NewRecord(time.Now(), slog.LevelWarn, fileSinkOverflow, 0)
	record.AddAttrs(
		slog.String("module", "diag"),
		slog.Uint64("dropped", dropped),
		slog.Int("queue_capacity", cap(s.queue)),
	)
	if err := s.currentHandler().Handle(context.Background(), record); err != nil {
		s.noteError(fmt.Errorf("diag: write overflow warning: %w", err))
	}
}
func (s *FileSink) takePendingOverflow() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.wake) != 0 {
		<-s.wake
	}
	if !s.overflowPending {
		return 0
	}
	dropped := s.overflowDropped
	s.overflowPending = false
	s.overflowDropped = 0
	return dropped
}
