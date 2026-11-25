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

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// DefaultFileSinkQueueCapacity is the bounded queue size (4096 records); a
// noisy module cannot starve the rest of the process.
const DefaultFileSinkQueueCapacity = 4096
const (
	fileSinkMode     = 0o600
	fileSinkOverflow = "diag.file_sink_overflow"
)

const (
	// DefaultLogFileMaxBytes is the active log rotation threshold.
	DefaultLogFileMaxBytes int64 = 8 << 20
	// DefaultLogRetentionBudgetBytes bounds compressed rotated segments.
	DefaultLogRetentionBudgetBytes int64 = 1 << 30
)

// DefaultLogRetentionAge is the retained-segment age limit until the saved
// Admin setting (config LoggingRetentionDays) is applied. The single writer
// checks it at startup, rotation, policy updates, and at the moment the oldest
// kept segment passes it (file_sink_maintenance.go).
const DefaultLogRetentionAge = 30 * 24 * time.Hour

// MaxLogRetentionAge is the longest age a setting may keep (3650 days). Boot
// opens its first sink with it so nothing is aged out before the saved setting
// is read and applied.
const MaxLogRetentionAge = 3650 * 24 * time.Hour

// MaxLogRetentionBudgetBytes is the largest size budget Admin accepts (65536 MiB). Boot opens the first sink with it,
// like MaxLogRetentionAge, so a start never prunes logs a larger saved budget should keep.
const MaxLogRetentionBudgetBytes int64 = 65536 << 20

// NewStderrSink returns a synchronous, human-readable slog handler. The standard
// text handler emits time, level, message, and attrs, including module.
func NewStderrSink(w io.Writer) slog.Handler {
	if w == nil {
		w = io.Discard
	}
	return slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
}

// FileSink is an asynchronous, bounded text or JSON-lines slog handler. The
// active file rotates at maxBytes; closed segments are compressed and retained
// by total compressed-byte budget and age. The in-memory queue always has
// DefaultFileSinkQueueCapacity (4096) entries.
type FileSink struct {
	path            string
	maxBytes        int64
	queue           chan fileSinkEvent
	wake            chan struct{}
	handler         slog.Handler
	format          string
	handlerMu       sync.RWMutex
	file            *os.File
	bytes           int64
	activeStart     time.Time
	lastEndNano     int64
	retentionMu     sync.RWMutex
	budgetBytes     int64
	maxAge          time.Duration
	policyUpdates   chan retentionUpdate
	mu              sync.Mutex
	closed          bool
	overflowPending bool
	overflowDropped uint64
	dropped         atomic.Uint64
	worker          sync.WaitGroup
	done            chan struct{} // closed when the consumer has exited
	errMu           sync.Mutex
	runtimeErrors   map[string]error
	writeErr        error // first irreversible record loss, never cleared
	failedWrites    uint64
	reopenAfter     time.Time
	reopened        bool
	pendingRotation *rotationReceipt
	nextAgeOut      time.Time   // set by pruneSegments; consumer goroutine only
	verbose         atomic.Bool // logging is verbose; pruneVerbose caps rolled segments
}

// fileSinkEvent is a record, or (ack non-nil) a flush marker the consumer
// acknowledges after writing every record queued before it.
type fileSinkEvent struct {
	handler slog.Handler
	record  slog.Record
	ack     chan error
}

// NewFileSink opens path and starts the single JSON-writing consumer. maxFiles
// is retained for source compatibility; retention uses the default byte/age policy.
func NewFileSink(path string, maxBytes int64, maxFiles int) (*FileSink, error) {
	return NewFormattedFileSink(path, "json", maxBytes, maxFiles)
}

// NewFormattedFileSink prepares an asynchronous rotating file sink in text or
// JSON-lines format. maxFiles is a compatibility parameter, not a retention cap.
// The caller may publish the sink only after construction succeeds.
func NewFormattedFileSink(path, format string, maxBytes int64, maxFiles int) (*FileSink, error) {
	if maxFiles < 0 {
		return nil, fmt.Errorf("diag: maxFiles must not be negative, got %d", maxFiles)
	}
	return NewRetainedFileSink(path, format, maxBytes, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
}

// NewRetainedFileSink prepares a bounded, asynchronous log sink with compressed
// segment retention. maxBytes applies to the active file; budgetBytes and
// maxAge bound closed segments, whichever is reached first.
func NewRetainedFileSink(path, format string, maxBytes, budgetBytes int64, maxAge time.Duration) (*FileSink, error) {
	if path == "" {
		return nil, errors.New("diag: file sink path is empty")
	}
	if format != "json" && format != "text" {
		return nil, fmt.Errorf("diag: unsupported file sink format %q", format)
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("diag: maxBytes must be positive, got %d", maxBytes)
	}
	if budgetBytes <= 0 {
		return nil, fmt.Errorf("diag: budgetBytes must be positive, got %d", budgetBytes)
	}
	if maxAge <= 0 {
		return nil, fmt.Errorf("diag: maxAge must be positive, got %s", maxAge)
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
		path:          path,
		maxBytes:      maxBytes,
		budgetBytes:   budgetBytes,
		maxAge:        maxAge,
		policyUpdates: make(chan retentionUpdate),
		queue:         make(chan fileSinkEvent, DefaultFileSinkQueueCapacity),
		wake:          make(chan struct{}, 1),
		done:          make(chan struct{}),
		file:          file,
		bytes:         info.Size(),
		activeStart:   info.ModTime(),
	}
	sink.setFormat(format)
	if err := sink.migrateLegacySegments(); err != nil {
		_ = sink.file.Close()
		return nil, fmt.Errorf("diag: migrate legacy log segments: %w", err)
	}
	sink.setLastSegmentEnd()
	sink.anchorActiveStart(info.ModTime())
	if sink.bytes > sink.maxBytes {
		if err := sink.rotate("oversized_at_open"); err != nil {
			if sink.file != nil {
				_ = sink.file.Close()
			}
			return nil, fmt.Errorf("diag: rotate existing log file: %w", err)
		}
	}
	if err := sink.pruneSegments(time.Now()); err != nil {
		if sink.file != nil {
			_ = sink.file.Close()
		}
		return nil, fmt.Errorf("diag: apply log retention: %w", err)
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

// consume is the sink's single writer. It wakes for a record, a flush, a
// policy update, or maintenance: an alarm armed for the moment the oldest
// kept segment ages out, or a failed step's retry. Idle and healthy, it
// waits on records alone.
func (s *FileSink) consume() {
	defer s.worker.Done()
	defer close(s.done)
	var maintenance statewatch.Alarm
	defer maintenance.Stop()
	s.writeMaintenanceReceipt()
	for {
		s.armMaintenance(&maintenance)
		select {
		case event, ok := <-s.queue:
			if !ok {
				s.writePendingOverflow()
				if s.file != nil {
					if err := s.file.Close(); err != nil {
						s.setOperationError("close", fmt.Errorf("diag: close log file: %w", err))
					}
					s.file = nil
				}
				return
			}
			s.writePendingOverflow()
			if event.ack != nil {
				event.ack <- s.flushError()
				continue
			}
			s.writeEvent(event)
		case <-s.wake:
		case <-maintenance.C():
			maintenance.Fired()
			s.maintain()
		case update := <-s.policyUpdates:
			err := s.applyRetention(update.budgetBytes, update.maxAge)
			update.done <- err
		}
	}
}
func (s *FileSink) writeEvent(event fileSinkEvent) {
	if event.handler != nil {
		if err := event.handler.Handle(context.Background(), event.record); err != nil {
			s.noteWriteError(fmt.Errorf("diag: write log record: %w", err))
		} else {
			s.reportWriteRecovery()
		}
	}
	s.reportReopen()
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
		s.noteWriteError(fmt.Errorf("diag: write overflow warning: %w", err))
	} else {
		s.reportWriteRecovery()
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
