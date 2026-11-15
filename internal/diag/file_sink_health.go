package diag

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

// Health and irreversible evidence loss are separate: repairing IO cannot
// resurrect a record that failed to write, nor make a later flush prove it did.
func (s *FileSink) setOperationError(operation string, err error) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.runtimeErrors == nil {
		s.runtimeErrors = make(map[string]error)
	}
	if err == nil {
		delete(s.runtimeErrors, operation)
	} else {
		s.runtimeErrors[operation] = err
	}
}
func (s *FileSink) noteWriteError(err error) {
	s.errMu.Lock()
	if s.writeErr == nil {
		s.writeErr = err
	}
	s.failedWrites++
	s.errMu.Unlock()
	s.setOperationError("write", err)
}
func (s *FileSink) flushError() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	var lost error
	if s.writeErr != nil {
		lost = fmt.Errorf("diag: %d record write(s) failed in this generation: %w", s.failedWrites, s.writeErr)
	}
	if dropped := s.dropped.Load(); dropped != 0 {
		lost = errors.Join(lost, fmt.Errorf("diag: queue rejected %d record(s) in this generation", dropped))
	}
	return errors.Join(lost, s.runtimeErrors["close"])
}
func (s *FileSink) storedError() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	var errs []error
	for _, key := range []string{"write", "reopen", "rotation", "retention", "close"} {
		if err := s.runtimeErrors[key]; err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Single-consumer only. Never log from here: this can run inside a slog
// handler's Write while that handler holds its own serialization mutex.
func (s *FileSink) ensureActive(force bool) error {
	if s.file != nil {
		return nil
	}
	if !force && time.Now().Before(s.reopenAfter) {
		return errors.New("diag: active log unavailable; reopen retry pending")
	}
	s.reopenAfter = time.Now().Add(time.Second)
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileSinkMode)
	if err != nil {
		err = fmt.Errorf("diag: reopen active log: %w", err)
		s.setOperationError("reopen", err)
		return err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		s.setOperationError("reopen", err)
		return err
	}
	s.file, s.bytes, s.activeStart = file, info.Size(), info.ModTime()
	s.reopened = true
	s.setOperationError("reopen", nil)
	return nil
}

// Recovery is written only after returning out of the original handler.
func (s *FileSink) reportReopen() {
	if !s.reopened {
		return
	}
	s.reopened = false
	if receipt := s.pendingRotation; receipt != nil {
		s.pendingRotation = nil
		s.emitRotatedReceipt(receipt.segment, receipt.compressed, receipt.uncompressed, "rotation_reopen_recovery")
		s.setOperationError("rotation", nil)
	}
	s.errMu.Lock()
	failed := s.failedWrites
	s.errMu.Unlock()
	s.writeRetentionReceipt("diag.log.reopened", "resume", "active_file_reopened",
		slog.Uint64("failed_record_writes", failed), slog.Bool("prior_lost_records_restored", false))
}

func (s *FileSink) maintain() {
	s.errMu.Lock()
	prior := s.runtimeErrors["retention"]
	s.errMu.Unlock()
	_ = s.ensureActive(false)
	s.reportReopen()
	s.rotateIfNeeded()
	err := s.pruneSegments(time.Now())
	s.setOperationError("retention", err)
	if err != nil && (prior == nil || prior.Error() != err.Error()) {
		s.writeRetentionReceipt("diag.log.retention_failed", "retry", "scheduled_retention",
			slog.String("error", err.Error()))
	} else if err == nil && prior != nil {
		s.writeRetentionReceipt("diag.log.retention_recovered", "resume", "scheduled_retention")
	}
}

// A successful write after an error does not restore the lost record. Preserve
// that distinction both in the durable recovery notice and in flushError.
func (s *FileSink) reportWriteRecovery() {
	s.errMu.Lock()
	prior, failed := s.runtimeErrors["write"], s.failedWrites
	delete(s.runtimeErrors, "write")
	s.errMu.Unlock()
	if prior != nil {
		s.writeRetentionReceipt("diag.log.write_recovered", "resume", "write_succeeded",
			slog.Uint64("failed_record_writes", failed), slog.Bool("prior_lost_records_restored", false))
	}
}
