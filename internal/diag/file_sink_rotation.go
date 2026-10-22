package diag

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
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
	s.bytes = 0
	if s.maxFiles > 0 {
		for i := s.maxFiles; i >= 1; i-- {
			rotated := s.rotatedPath(i)
			if i == s.maxFiles {
				if err := os.Remove(rotated); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove %s: %w", rotated, err)
				}
				continue
			}
			if err := os.Rename(rotated, s.rotatedPath(i+1)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("rename %s: %w", rotated, err)
			}
		}
		if err := os.Rename(s.path, s.rotatedPath(1)); err != nil {
			return fmt.Errorf("rename active log: %w", err)
		}
	}
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fileSinkMode)
	if err != nil {
		return fmt.Errorf("open rotated log: %w", err)
	}
	s.file = file
	return nil
}
func (s *FileSink) rotatedPath(index int) string {
	return s.path + "." + strconv.Itoa(index)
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
