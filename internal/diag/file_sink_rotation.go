package diag

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

type rotationReceipt struct {
	segment                  string
	compressed, uncompressed int64
}

func (s *FileSink) rotateIfNeeded() {
	if s.bytes <= s.maxBytes {
		return
	}
	if err := s.rotate("rotation_threshold"); err != nil {
		s.setOperationError("rotation", fmt.Errorf("diag: rotate log file: %w", err))
	}
}

// rotate compresses the active file into a segment. cause names why on the
// diag.log.rotated receipt: rotation_threshold for a file that grew past
// maxBytes while running, oversized_at_open for one the previous session left
// past maxBytes (its bytes belong to that session, not to this one).
func (s *FileSink) rotate(cause string) error {
	if s.file == nil {
		return errors.New("diag: file sink is unavailable")
	}
	if err := s.file.Close(); err != nil {
		s.file = nil
		return fmt.Errorf("close active log: %w", err)
	}
	s.file = nil
	start := s.activeStart
	if start.IsZero() {
		start = time.Now()
	}
	endNano := s.nextSegmentEnd(start)
	segment, compressed, uncompressed, err := s.compressSegment(s.path, start.UnixNano(), endNano)
	if err != nil {
		_ = s.ensureActive(true)
		return fmt.Errorf("compress active log: %w", err)
	}
	s.pendingRotation = &rotationReceipt{segment, compressed, uncompressed}
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileSinkMode)
	if err != nil {
		return fmt.Errorf("open new active log: %w", err)
	}
	s.file = file
	s.bytes = 0
	s.activeStart = time.Unix(0, endNano).UTC()
	s.pendingRotation = nil
	s.emitRotatedReceipt(segment, compressed, uncompressed, cause)
	s.setOperationError("rotation", nil)
	s.setOperationError("retention", s.pruneSegments(time.Now()))
	return nil
}

// Close stops admission, drains the bounded queue on the consumer goroutine,
// emits any final overflow warning, and closes the active file.
func (s *FileSink) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	s.worker.Wait()
	return errors.Join(s.storedError(), s.flushError())
}

type fileSinkWriter struct{ sink *FileSink }

func (w fileSinkWriter) Write(p []byte) (int, error) {
	if err := w.sink.ensureActive(false); err != nil {
		return 0, err
	}
	n, err := w.sink.file.Write(p)
	w.sink.bytes += int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

var _ slog.Handler = (*FileSink)(nil)
var _ slog.Handler = (*fileSinkHandler)(nil)
var _ io.Closer = (*FileSink)(nil)
