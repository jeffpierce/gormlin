package diag

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

func (s *FileSink) rotateIfNeeded() {
	if s.bytes <= s.maxBytes {
		return
	}
	if err := s.rotate(); err != nil {
		s.noteError(fmt.Errorf("diag: rotate log file: %w", err))
	}
}

func (s *FileSink) rotate() error {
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
		s.reopenActive()
		return fmt.Errorf("compress active log: %w", err)
	}
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fileSinkMode)
	if err != nil {
		return fmt.Errorf("open new active log: %w", err)
	}
	s.file = file
	s.bytes = 0
	s.activeStart = time.Unix(0, endNano).UTC()
	s.emitRotatedReceipt(segment, compressed, uncompressed, "rotation_threshold")
	if err := s.pruneSegments(time.Now()); err != nil {
		return fmt.Errorf("prune after rotation: %w", err)
	}
	s.clearError()
	return nil
}

func (s *FileSink) reopenActive() {
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileSinkMode)
	if err != nil {
		s.noteError(fmt.Errorf("reopen active log after failed rotation: %w", err))
		return
	}
	s.file = file
	if info, err := file.Stat(); err == nil {
		s.bytes = info.Size()
		s.activeStart = info.ModTime()
	}
}

func (s *FileSink) noteError(err error) {
	if err == nil {
		return
	}
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		s.err = err
	}
}

func (s *FileSink) storedError() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

func (s *FileSink) clearError() {
	s.errMu.Lock()
	s.err = nil
	s.errMu.Unlock()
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
	return s.storedError()
}

type fileSinkWriter struct{ sink *FileSink }

func (w fileSinkWriter) Write(p []byte) (int, error) {
	if w.sink.file == nil {
		return 0, errors.New("diag: file sink is unavailable")
	}
	n, err := w.sink.file.Write(p)
	w.sink.bytes += int64(n)
	return n, err
}

var _ slog.Handler = (*FileSink)(nil)
var _ slog.Handler = (*fileSinkHandler)(nil)
var _ io.Closer = (*FileSink)(nil)
